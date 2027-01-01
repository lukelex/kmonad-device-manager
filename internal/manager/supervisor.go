package manager

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

type validatedConfig struct {
	device     string
	signature  string
	launchPath string
}

// Reporting may reuse this pass's Linux observations. Never use them for
// launch, validation, signaling, or a later API request.
type configObservation struct {
	device       string
	availability platform.DeviceAvailability
	process      *processState
	healthy      bool
}

var retryJitter = func(max time.Duration) time.Duration {
	if max <= 0 {
		return 0
	}
	return time.Duration(rand.Int63n(int64(max) + 1))
}

func (m *manager) reconcile(now time.Time) []statusConfig {
	if host.Features().DeviceFile {
		m.observations = make(map[string]configObservation, len(m.states))
		defer func() { m.observations = nil }()
	}
	defer m.refreshPublicState()
	m.reconciles.Add(1)
	m.refreshKMonadAvailability(now)
	m.refreshInventory()
	stopDeadline := now.Add(m.stopTimeout)
	configCount := 0
	if unsafe, err := worldWritable(m.configDir); err != nil && !os.IsNotExist(err) {
		logf("cannot inspect configuration directory: %v", err)
		m.stopAll(stopDeadline)
		return m.writeStatus()
	} else if unsafe {
		logf("configuration directory is writable by other users; refusing to run configurations from it")
		m.stopAll(stopDeadline)
		return m.writeStatus()
	}

	configs, err := m.configurationPaths()
	if err != nil {
		logf("cannot enumerate configurations: %v", err)
		configs = nil
	}

	names := m.claimNames()
	// Shared inputs can overlap even when their product strings differ.
	// Keep an existing owner through edits. Never elect a new one from a
	// conflicting set based on filesystem ordering.
	shared := host.Features().SharedSupervision
	var claims desktopClaims
	if shared {
		claims = m.desktopClaims(configs[:min(len(configs), m.maxConfigs)], stopDeadline)
	}
	activeConfigs := resetStateMap(m.activeConfigs, len(configs))
	activeDevices := resetStateMap(m.activeDevices, min(len(configs), m.maxConfigs))
	m.activeConfigs, m.activeDevices = activeConfigs, activeDevices
	// Bound the total wait for control replies across all keyboards in a pass.
	reloadBudget := 200 * time.Millisecond
	for _, config := range configs {
		name := names.name(config)
		activeConfigs[config] = struct{}{}
		if shared {
			delete(m.duplicates, config)
		}
		configCount++
		if configCount > m.maxConfigs {
			logConfigEvent("configuration_limit", config, "configuration limit reached", map[string]any{"limit": m.maxConfigs})
			m.stopAndDelete(config, stopDeadline)
			continue
		}
		before, err := fileSignature(config)
		if err != nil {
			logf("cannot inspect %s; stopping it: %v", name, err)
			m.stopAndDelete(config, stopDeadline)
			continue
		} else if before.WorldWritable() {
			logf("configuration %s is writable by other users; refusing to run it", name)
			m.stopAndDelete(config, stopDeadline)
			continue
		}

		device, data, err := readConfigAfterStat(config, m.maxConfigBytes, before)
		if err != nil {
			if state := m.states[config]; shared && errors.Is(err, errSharedSelector) && keepSharedOwner(state, "") {
				state.failureReason = err.Error()
				continue
			}
			if errors.Is(err, errConfigChanged) {
				logf("configuration %s changed while it was being read; retrying", name)
				continue
			}
			logf("cannot read %s; stopping it: %v", name, err)
			m.stopAndDelete(config, stopDeadline)
			continue
		}
		if shared && claims.conflicts(config, device) {
			if state := m.states[config]; keepSharedOwner(state, "") {
				state.failureReason = "replacement overlaps another keyboard mapping; keeping the last known-good mapping"
				continue
			}
			m.duplicates[config] = "desktop-capture"
			m.stopAndDelete(config, stopDeadline)
			continue
		}
		availability := host.DeviceAvailability(device)
		if m.observations != nil {
			m.observations[config] = configObservation{device: device, availability: availability}
		}
		if availability != platform.DeviceConnected {
			if state := m.states[config]; shared && keepSharedOwner(state, device) {
				state.failureReason = "replacement input is unavailable; keeping the last known-good mapping"
				continue
			}
			m.stopAndDelete(config, stopDeadline)
			continue
		}
		identity, err := deviceID(device)
		if err != nil {
			logf("%s vanished while checking its device; stopping it", name)
			m.stopAndDelete(config, stopDeadline)
			continue
		}
		if m.identifyingDevice(identity) || m.probingDevice(identity) {
			if state := m.states[config]; state != nil {
				m.stopProcess(config, state, stopDeadline)
				transitionPhase(state, phaseStopped)
			}
			continue
		}
		if primary, ok := activeDevices[identity]; ok {
			if state := m.states[config]; state != nil {
				transitionPhase(state, phaseDuplicate)
			}
			if m.duplicates[config] != identity {
				logConfigEvent("duplicate_configuration", config, "configuration uses a device already claimed by another configuration", map[string]any{"primary": filepath.Base(primary), "device_id": identity})
				m.duplicates[config] = identity
			}
			m.stopAndDelete(config, stopDeadline)
			continue
		}
		activeDevices[identity] = config
		delete(m.duplicates, config)

		state := m.states[config]
		if state == nil {
			state = &configState{phase: phaseDiscovered}
			m.states[config] = state
		}
		signature := configurationDigest(data)
		changed := state.preferencesChanged || state.deviceID != identity || state.signature != signature
		if !changed && state.process != nil && (shared || state.pendingSignature != "") {
			state.lastReload = ""
			transitionPhase(state, phaseRunning)
			if state.pendingSignature != "" {
				state.pendingSignature = ""
				state.retryAfter = time.Time{}
			}
			state.failureReason = ""
		}
		validation := m.takePrevalidated(config, signature)
		if !changed && state.process != nil && validation != nil {
			_ = removeConfigSnapshot(validation.launchPath)
			validation = nil
		}
		if changed && state.process != nil {
			if state.pendingSignature == signature && now.Before(state.retryAfter) {
				m.recoverPending(config, state, identity, now, stopDeadline)
				if validation != nil {
					_ = removeConfigSnapshot(validation.launchPath)
				}
				continue
			}
			if validation == nil {
				validation, err = m.validateConfigSnapshot(config, device, signature, data)
			}
			if err != nil {
				state.lastReload = "validation rejected"
				state.pendingSignature = signature
				m.scheduleRetry(config, state, now, err.Error())
				m.recoverPending(config, state, identity, now, stopDeadline)
				logConfigEvent("rollback_last_good", config, "new configuration failed validation; keeping the last known-good process", map[string]any{"error": err.Error()})
				continue
			}
			p := state.process
			if !state.preferencesChanged && p.control != nil && reloadBudget > 0 && state.deviceID == identity &&
				p.inputTarget == device && m.processHealthy(config, p) {
				start := time.Now()
				ok := p.reloadValidated(validation, reloadBudget)
				reloadBudget -= time.Since(start)
				state.lastReload = "restart fallback"
				if ok {
					state.lastReload = "reloaded"
					_ = removeConfigSnapshot(validation.launchPath)
					state.signature, state.lastKnownGoodSignature = signature, signature
					state.pendingSignature, state.failureReason = "", ""
					state.failures, state.retryAfter = 0, time.Time{}
					transitionPhase(state, phaseRunning)
					logConfigEvent("process_reloaded", config, "KMonad reloaded validated bindings", map[string]any{"pid": p.pid})
					continue
				}
			}
		}
		if changed {
			previous := state.process
			m.stopProcess(config, state, stopDeadline)
			if state.preferencesChanged && previous != nil {
				id := m.engineID(config)
				if a := m.pendingSettings[id]; a != nil && a.resetState && !processStillRunning(previous) {
					a.cleared = m.clearEngineState(id) == nil
				}
			}
			state.failures = 0
			state.retryAfter = time.Time{}
			if state.lastReload == "validation rejected" {
				state.lastReload = ""
			}
			state.preferencesChanged = false
			state.deviceID = identity
			state.signature = signature
			state.pendingSignature = ""
			state.failureReason = ""
		}

		if state.process != nil {
			healthy := m.processHealthy(config, state.process)
			if m.observations != nil {
				observation := m.observations[config]
				observation.process, observation.healthy = state.process, healthy
				m.observations[config] = observation
			}
			if !healthy {
				if state.process.unhealthySince.IsZero() {
					state.process.unhealthySince = now
				} else if now.Sub(state.process.unhealthySince) >= m.watchdogTimeout {
					logConfigEvent("watchdog_timeout", config, "KMonad process failed the watchdog check", map[string]any{"pid": state.process.pid})
					m.stopProcess(config, state, stopDeadline)
					m.scheduleRetry(config, state, now, "watchdog timeout")
					continue
				}
			} else {
				state.process.unhealthySince = time.Time{}
				if err := m.confirmManagedConfigurationActive(config); err != nil {
					logConfigEvent("active_revision_persist_failed", config, "could not persist the active managed revision", map[string]any{"error": err.Error()})
				}
			}
			select {
			case <-state.process.done:
				process := state.process
				if c := process.control; c != nil && c.persistence != nil {
					state.persistenceFailed = c.persistence.failed.Load()
				}
				var exitErr error
				if process.exitResult != nil {
					exitErr = <-process.exitResult
				}
				if exitErr != nil {
					logConfigEvent("process_exited", config, "KMonad process exited", map[string]any{"error": exitErr.Error()})
				}
				_ = host.CleanupDescendants(process.pid, process.info)
				releaseProcessResources(config, process)
				closeProcessHandle(process)
				cleanupLaunchSnapshot(config, process)
				state.process = nil
				reason := "process exited"
				if exitErr != nil {
					reason = "process exited: " + exitErr.Error()
				}
				m.scheduleRetry(config, state, now, reason)
			default:
				if now.Sub(state.process.startedAt) >= 30*time.Second {
					state.failures = 0
					state.retryAfter = time.Time{}
				}
				continue
			}
		}
		if now.Before(state.retryAfter) {
			if validation != nil {
				_ = removeConfigSnapshot(validation.launchPath)
			}
			transitionPhase(state, phaseWaiting)
			continue
		}
		m.startConfig(config, state, now, device, signature, data, validation)
		if shared && state.process != nil && host.KMonadForms().IsBinding(device) {
			m.desktopOwners[config] = device
		}
	}

	for config := range m.states {
		if _, active := activeConfigs[config]; !active {
			m.stopAndDelete(config, stopDeadline)
		}
	}
	for config := range m.duplicates {
		if _, active := activeConfigs[config]; !active {
			delete(m.duplicates, config)
		}
	}
	return m.writeStatusWithNames(names)
}

// A bad edit must neither displace a live mapping nor keep a disconnected
// product running just because the replacement has a different selector.
func keepSharedOwner(state *configState, replacement string) bool {
	if state == nil || state.process == nil || !processStillRunning(state.process) {
		return false
	}
	active := state.process.inputTarget
	return active != "" && active != replacement && deviceReady(active)
}

// A rejected edit must not suspend health checks. Recover only the exact
// validated bytes for the same keyboard, never a stale device binding.
func (m *manager) recoverPending(config string, s *configState, identity string, now, deadline time.Time) {
	p := s.process
	if p == nil || s.deviceID != identity || s.signature == "" || s.signature != s.lastKnownGoodSignature {
		return
	}
	if processStillRunning(p) {
		if m.processHealthy(config, p) {
			p.unhealthySince = time.Time{}
			return
		}
		if p.unhealthySince.IsZero() {
			p.unhealthySince = now
			return
		}
		if now.Sub(p.unhealthySince) < m.watchdogTimeout {
			return
		}
	}
	data, err := readFileLimited(p.launchPath, m.maxConfigBytes)
	if err != nil || configurationDigest(data) != s.signature {
		return
	}
	target, err := deviceFileFromData(data)
	if err != nil || target != p.inputTarget {
		return
	}
	good, err := m.validateConfigSnapshot(config, target, s.signature, data)
	if err != nil {
		return
	}
	reason := s.failureReason
	m.stopProcess(config, s, deadline)
	m.startConfig(config, s, now, target, s.signature, data, good)
	if s.process != nil {
		s.failureReason = reason
		logConfigEvent("known_good_recovered", config, "recovered known-good keyboard during rejected edit", nil)
	}
}

func (m *manager) takePrevalidated(config, signature string) *validatedConfig {
	if m.prevalidated == nil {
		return nil
	}
	validation := m.prevalidated[config]
	if validation == nil {
		return nil
	}
	delete(m.prevalidated, config)
	if validation.signature != signature {
		_ = removeConfigSnapshot(validation.launchPath)
		return nil
	}
	return validation
}

func (m *manager) stopAndDelete(config string, deadline time.Time) {
	if state := m.states[config]; state != nil {
		m.stopProcess(config, state, deadline)
		delete(m.states, config)
	}
}

func (m *manager) stopAll(deadline time.Time) {
	states := make(map[string]*configState, len(m.states))
	for config, state := range m.states {
		states[config] = state
		delete(m.states, config)
	}
	m.stopStates(states, deadline)
}

func (m *manager) stopStates(states map[string]*configState, deadline time.Time) {
	for config, state := range states {
		m.stopProcess(config, state, deadline)
	}
}

func (m *manager) startConfig(config string, state *configState, now time.Time, device, signature string, data []byte, validation *validatedConfig) {
	transitionPhase(state, phaseValidating)
	if validation == nil {
		var err error
		validation, err = m.validateConfigSnapshot(config, device, signature, data)
		if err != nil {
			if os.IsNotExist(err) {
				state.failureReason = "configuration disappeared during validation"
				logConfigEvent("configuration_disappeared", config, "configuration disappeared during validation", nil)
				state.retryAfter = now.Add(time.Second)
				transitionPhase(state, phaseWaiting)
				return
			}
			m.failures.Add(1)
			transitionPhase(state, phaseFailed)
			logConfigEvent("validation_failed", config, "configuration startup failed", map[string]any{"error": err.Error()})
			m.scheduleRetry(config, state, now, err.Error())
			return
		}
	}
	cleanupValidation := true
	defer func() {
		if cleanupValidation {
			_ = removeConfigSnapshot(validation.launchPath)
		}
	}()
	identity, identityErr := deviceID(validation.device)
	if !deviceReady(validation.device) || identityErr != nil || (state.deviceID != "" && identity != state.deviceID) {
		logConfigEvent("device_disappeared", config, "input device disappeared during startup", map[string]any{"device": validation.device})
		state.retryAfter = time.Time{}
		transitionPhase(state, phaseWaiting)
		return
	}

	stdout, stderr := childOutputWriters(config)
	child, control, err := m.startWithPreferences(m.kmonadCommand, config, validation.launchPath, stdout, stderr)
	if err != nil {
		m.failures.Add(1)
		logConfigEvent("process_start_failed", config, "failed to start KMonad", map[string]any{"error": err.Error()})
		m.scheduleRetry(config, state, now, "process start failed: "+err.Error())
		return
	}
	process := newProcessState(child)
	if m.resourcePolicy != nil {
		process.releaseResources, err = m.resourcePolicy(filepath.Base(config), process.pid)
		if err != nil {
			logConfigEvent("resource_attach_failed", config, "failed to isolate KMonad process", map[string]any{"error": err.Error()})
			signalProcess(process, platform.SignalKill)
			_ = child.Wait()
			if control != nil {
				control.close()
			}
			closeProcessHandle(process)
			m.failures.Add(1)
			m.scheduleRetry(config, state, now, "resource isolation failed: "+err.Error())
			return
		}
	}
	if control != nil {
		control.layers = declaredLayers(data)
	}
	process.control = control
	if control == nil {
		_, source := host.Engine()
		process.controlUnavailable = source == "bundled" || m.preferencesFor(config, m.engineID(config)).requested()
	}
	state.persistenceFailed = false
	process.done = make(chan struct{})
	process.exitResult = make(chan error, 1)
	process.startedAt = now
	process.launchPath = validation.launchPath
	process.inputTarget = validation.device
	state.process = process
	cleanupValidation = false
	state.lastKnownGoodSignature = signature
	state.failureReason = ""
	m.starts.Add(1)
	transitionPhase(state, phaseRunning)
	logConfigEvent("process_started", config, "KMonad process started", map[string]any{"pid": process.pid})
	var flushed chan struct{}
	var stopping chan struct{}
	if control != nil {
		flushed = make(chan struct{})
		stopping = make(chan struct{})
		go func() {
			defer close(flushed)
			control.run(process, stopping)
		}()
	}
	go func() {
		process.exitResult <- child.Wait()
		if control != nil {
			close(stopping)
			select {
			case <-flushed:
			case <-time.After(100 * time.Millisecond):
			}
		}
		close(process.done)
	}()
}

func (m *manager) validateConfigSnapshot(config, device, signature string, data []byte) (*validatedConfig, error) {
	launchPath, err := createConfigSnapshot(config, data)
	if err != nil {
		return nil, err
	}
	validation := &validatedConfig{device: device, signature: signature, launchPath: launchPath}
	if err := m.dryRun(launchPath); err != nil {
		_ = removeConfigSnapshot(launchPath)
		return nil, fmt.Errorf("KMonad dry-run failed for %s: %w", config, err)
	}
	if _, err := os.Stat(config); err != nil {
		_ = removeConfigSnapshot(launchPath)
		return nil, err
	}
	return validation, nil
}

// KMonad reads its original argv path. Keep the dry-run snapshot available
// for a normal restart until the engine acknowledges the new bindings.
func (p *processState) reloadValidated(candidate *validatedConfig, budget time.Duration) bool {
	staging := candidate.launchPath + ".reload"
	if err := os.Link(candidate.launchPath, staging); err != nil {
		return false
	}
	if err := os.Rename(staging, p.launchPath); err != nil {
		_ = removeConfigSnapshot(staging)
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	return (runtimeTarget{p.control, "reload"}).execute(ctx).err == nil
}

func releaseProcessResources(config string, process *processState) {
	if process.releaseResources == nil {
		return
	}
	if err := process.releaseResources(); err != nil {
		logConfigEvent("resource_cleanup_failed", config, "failed to release KMonad process resources", map[string]any{"error": err.Error()})
	}
	process.releaseResources = nil
}

func (m *manager) dryRun(config string) error {
	return dryRunContext(context.Background(), m.kmonadCommand, m.dryRunTimeout, config)
}

func dryRunContext(ctx context.Context, command string, timeout time.Duration, config string) error {
	stdout, stderr := childOutputWriters(config)
	err := dryRunContextWithWriters(ctx, command, timeout, config, stdout, stderr)
	return err
}

// dryRunContextOutput captures a bounded validator diagnostic stream for an
// API preview. Preview diagnostics are not written to manager logs because a
// client must receive only translated, submitted-text coordinates.
func dryRunContextOutput(ctx context.Context, command string, timeout time.Duration, config string) (string, error) {
	output := &limitedOutputBuffer{limit: 64 * 1024}
	err := dryRunContextWithWriters(ctx, command, timeout, config, output, output)
	return output.String(), err
}

func dryRunContextWithWriters(ctx context.Context, command string, timeout time.Duration, config string, stdout, stderr io.Writer) error {
	child, err := host.StartKMonad(command, []string{"--dry-run", config}, stdout, stderr)
	if err != nil {
		return err
	}
	process := newProcessState(child)
	defer closeProcessHandle(process)
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	if timeout <= 0 {
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			signalProcess(process, platform.SignalKill)
			<-done
			return ctx.Err()
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		signalProcess(process, platform.SignalKill)
		select {
		case <-done:
		case <-time.After(time.Second):
			return fmt.Errorf("KMonad dry-run did not exit after cancellation")
		}
		return ctx.Err()
	case <-timer.C:
		signalProcess(process, platform.SignalKill)
		select {
		case <-done:
		case <-time.After(time.Second):
			return fmt.Errorf("KMonad dry-run timed out after %s and did not exit after forced termination", timeout)
		}
		return fmt.Errorf("KMonad dry-run timed out after %s", timeout)
	}
}

type limitedOutputBuffer struct {
	mu    sync.Mutex
	data  bytes.Buffer
	limit int
}

func (buffer *limitedOutputBuffer) Write(data []byte) (int, error) {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	if buffer.data.Len() < buffer.limit {
		remaining := buffer.limit - buffer.data.Len()
		if remaining > len(data) {
			remaining = len(data)
		}
		_, _ = buffer.data.Write(data[:remaining])
	}
	return len(data), nil
}

func (buffer *limitedOutputBuffer) String() string {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.data.String()
}

func (m *manager) scheduleRetry(config string, state *configState, now time.Time, reason string) {
	state.failures++
	state.failureReason = reason
	delay := retryDelay(state.failures)
	state.retryAfter = now.Add(delay)
	transitionPhase(state, phaseFailed)
	logConfigEvent("retry_scheduled", config, "retry scheduled", map[string]any{"delay_seconds": int(delay / time.Second), "attempt": state.failures})
}

func retryDelay(failures int) time.Duration {
	base := 60 * time.Second
	if failures > 0 && failures < 6 {
		base = time.Duration(1<<failures) * time.Second
	}
	jitterRange := base / 4
	if jitterRange == 0 {
		return base
	}
	return base - jitterRange/2 + retryJitter(jitterRange)
}

func (m *manager) stopProcess(config string, state *configState, deadline time.Time) {
	process := state.process
	if process == nil {
		transitionPhase(state, phaseStopped)
		return
	}
	m.stops.Add(1)
	logConfigEvent("process_stopping", config, "stopping KMonad process", map[string]any{"pid": process.pid})
	if !m.ownsProcess(config, process) {
		logConfigEvent("ownership_lost", config, "refusing to signal a process that no longer matches", map[string]any{"pid": process.pid})
		state.process = nil
		closeProcessHandle(process)
		cleanupLaunchSnapshot(config, process)
		releaseProcessResources(config, process)
		transitionPhase(state, phaseStopped)
		return
	}
	signalProcess(process, platform.SignalTerminate)
	if !waitForProcess(process.done, deadline) {
		logConfigEvent("process_killed", config, "KMonad did not stop before the deadline", map[string]any{"pid": process.pid})
		signalProcess(process, platform.SignalKill)
		_ = waitForProcess(process.done, time.Now().Add(100*time.Millisecond))
	} else {
		state.process = nil
		closeProcessHandle(process)
		cleanupLaunchSnapshot(config, process)
		releaseProcessResources(config, process)
		return
	}
	state.process = nil
	closeProcessHandle(process)
	cleanupLaunchSnapshot(config, process)
	releaseProcessResources(config, process)
	transitionPhase(state, phaseStopped)
}

func cleanupLaunchSnapshot(config string, process *processState) {
	if err := removeConfigSnapshot(process.launchPath); err != nil {
		logConfigEvent("snapshot_cleanup_failed", config, "failed to remove validated configuration snapshot", map[string]any{"path": process.launchPath, "error": err.Error()})
	}
}

func waitForProcess(done <-chan struct{}, deadline time.Time) bool {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

func (m *manager) ownsProcess(config string, process *processState) bool {
	if process == nil || process.pid <= 0 {
		return false
	}
	pid := process.pid
	launchPath := process.launchPath
	if launchPath == "" {
		launchPath = config
	}
	return process.info.StartTick != 0 && processStartTime(pid) == process.info.StartTick && processMatchesCommand(pid, m.kmonadCommand, launchPath)
}

func (m *manager) processHealthy(config string, process *processState) bool {
	if process.control != nil && process.control.failed.Load() {
		return false
	}
	if !m.ownsProcess(config, process) {
		return false
	}
	return host.ProcessResponsive(process.pid)
}

func (m *manager) reportedHealthy(config string, process *processState) bool {
	if observation, ok := m.observations[config]; ok && observation.process == process {
		return observation.healthy && processStillRunning(process)
	}
	return m.processHealthy(config, process)
}

func processStillRunning(process *processState) bool {
	select {
	case <-process.done:
		return false
	default:
		return true
	}
}

func signalProcess(process *processState, signal platform.Signal) {
	if process == nil || process.pid <= 0 {
		return
	}
	_ = host.SignalChild(process.pid, process.info, signal)
}

func (m *manager) cleanup() {
	m.cancelIdentification()
	m.cancelProbe()
	for path, validation := range m.prevalidated {
		_ = removeConfigSnapshot(validation.launchPath)
		delete(m.prevalidated, path)
	}
	deadline := time.Now().Add(m.stopTimeout)
	states := m.states
	m.states = make(map[string]*configState)
	m.stopStates(states, deadline)
	if m.statusPath != "" {
		_ = os.Remove(m.statusPath)
	}
}
