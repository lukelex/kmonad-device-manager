package manager

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

func (m *manager) writeStatus() []statusConfig {
	return m.writeStatusWithNames(nil)
}

func (m *manager) writeStatusWithNames(names claimNames) []statusConfig {
	if m.statusPath == "" {
		return nil
	}
	inputs, err := m.configurationInputs()
	if err != nil && !os.IsNotExist(err) {
		m.statusWriteFailed(err)
		return nil
	}
	pid := os.Getpid()
	status := statusFile{PID: pid, ProcessStart: processStartTime(pid), UpdatedAt: time.Now(), ConfigDir: m.configDir}
	if len(inputs.paths) > 0 {
		status.Configurations = make([]statusConfig, 0, len(inputs.paths))
	}
	if names == nil {
		names = m.claimNames()
	}
	owners := make(map[string]int, len(m.states))
	for _, state := range m.states {
		owners[state.deviceID]++
	}
	for _, config := range inputs.paths {
		item := statusConfig{Name: names.name(config), State: "waiting", Healthy: false, ReasonCode: ReasonConfigurationDiscovered, Reason: "configuration not loaded"}
		observation, checked := m.observations[config]
		input := parsedInput{device: observation.device}
		if !checked {
			input = inputs.read(config, nil)
			if input.err == nil {
				observation.availability = host.DeviceAvailability(input.device)
			}
		}
		if input.err == nil {
			item.Device = input.device
			item.Availability, item.AvailabilityReasonCode, item.Reason = availabilityDetails(observation.availability)
			item.Connected = item.Availability == DeviceConnected
			if !item.Connected {
				item.ReasonCode = item.AvailabilityReasonCode
			} else {
				item.Reason = "configuration not loaded"
			}
		} else {
			item.FailureReason = fmt.Sprintf("cannot read configuration %s: %v", config, input.err)
		}
		if identity, err := deviceID(item.Device); err == nil {
			others := owners[identity]
			if state := m.states[config]; state != nil && state.deviceID == identity {
				others--
			}
			if _, duplicate := m.duplicates[config]; duplicate || others > 0 {
				item.State = "duplicate"
				item.Availability = DeviceConflicting
				item.AvailabilityReasonCode = ReasonDeviceConflicting
				item.ReasonCode = ReasonDeviceConflicting
				item.Reason = "duplicate device claim"
			}
		}
		if state := m.states[config]; state != nil {
			item.Engine = state.engineHealth()
			item.Failures = state.failures
			item.RetryAfter = state.retryAfter
			item.FailureReason = state.failureReason
			item.LastKnownGoodSignature = state.lastKnownGoodSignature
			if state.phase != "" {
				item.State = string(state.phase)
			}
			if state.process != nil {
				item.State = "running"
				item.Healthy = m.reportedHealthy(config, state.process)
				item.ReasonCode = ReasonRuntimeRunning
				item.Reason = "process healthy"
				if !item.Healthy {
					if host.Features().SharedSupervision {
						item.State = "waiting"
					}
					item.ReasonCode = ReasonRuntimeProcessUnhealthy
					item.Reason = "process ownership or health check failed"
				}
				item.ProcessID = state.process.pid
				// Healthy means ownership just verified this exact start tick.
				// Still report the observed tick for an unowned or exited PID.
				item.ProcessStart = state.process.info.StartTick
				if !item.Healthy {
					item.ProcessStart = processStartTime(item.ProcessID)
				}
				item.ProcessGroupID = state.process.info.GroupID
				item.LaunchPath = state.process.launchPath
			} else if time.Now().Before(state.retryAfter) {
				item.State = "backoff"
			} else if item.Device == "" || item.Availability != DeviceConnected {
				item.State = "waiting"
			}
		}
		status.Configurations = append(status.Configurations, item)
	}
	sort.Slice(status.Configurations, func(i, j int) bool {
		return status.Configurations[i].Name < status.Configurations[j].Name
	})
	data, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		m.statusWriteFailed(err)
		return nil
	}
	if err := writeAtomicFile(m.statusPath, append(data, '\n'), 0o600); err != nil {
		m.statusWriteFailed(err)
	}
	return status.Configurations
}

func (m *manager) statusWriteFailed(err error) {
	m.statusFailures.Add(1)
	logf("cannot persist manager status: %v", err)
}

func readStatusFile(path string) *statusFile {
	data, err := host.ReadStateFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			logf("cannot read manager status: %v", err)
		}
		return nil
	}
	var status statusFile
	if err := json.Unmarshal(data, &status); err != nil {
		logf("cannot decode manager status: %v", err)
		return nil
	}
	return &status
}

func (m *manager) restoreBackoff(status *statusFile) {
	if status == nil {
		return
	}
	for _, item := range status.Configurations {
		if item.Failures == 0 && item.RetryAfter.IsZero() && item.FailureReason == "" && item.LastKnownGoodSignature == "" {
			continue
		}
		config := filepath.Join(m.configDir, item.Name)
		m.states[config] = &configState{
			phase:                  phaseFailed,
			failures:               item.Failures,
			retryAfter:             item.RetryAfter,
			failureReason:          item.FailureReason,
			lastKnownGoodSignature: item.LastKnownGoodSignature,
		}
	}
}

func readDeviceFile(config string) (string, error) {
	return readDeviceFileWithLimit(config, defaultMaxConfigBytes)
}

func readDeviceFileWithLimit(config string, maxBytes int64) (string, error) {
	data, err := readFileLimited(config, maxBytes)
	if err != nil {
		return "", err
	}
	return deviceFileFromData(data)
}

func readConfig(path string) (string, string, error) {
	return readConfigWithLimit(path, defaultMaxConfigBytes)
}

func readConfigWithLimit(path string, maxBytes int64) (string, string, error) {
	device, signature, _, err := readConfigDataWithLimit(path, maxBytes)
	return device, signature, err
}

func readConfigDataWithLimit(path string, maxBytes int64) (string, string, []byte, error) {
	before, err := fileSignature(path)
	if err != nil {
		return "", "", nil, err
	}
	device, data, err := readConfigAfterStat(path, maxBytes, before)
	if err != nil {
		return "", "", nil, err
	}
	return device, configurationDigest(data), data, nil
}

func readConfigAfterStat(path string, maxBytes int64, before platform.FileSignature) (string, []byte, error) {
	data, err := readFileLimited(path, maxBytes)
	if err != nil {
		return "", nil, err
	}
	after, err := fileSignature(path)
	if err != nil {
		return "", nil, err
	}
	if before != after {
		return "", nil, errConfigChanged
	}
	device, err := deviceFileFromData(data)
	if err != nil {
		return "", nil, err
	}
	return device, data, nil
}

const defaultMaxConfigBytes int64 = 1 << 20

const configSnapshotPrefix = ".kmonad-device-manager-snapshot-"

func createConfigSnapshot(config string, data []byte) (string, error) {
	base, err := snapshotWorkspace()
	if err != nil {
		return "", err
	}
	path, err := createSnapshot(base, configSnapshotPrefix+filepath.Base(config)+"-", data)
	if err != nil {
		return "", fmt.Errorf("cannot write snapshot workspace %s: %w", base, err)
	}
	return path, nil
}

func snapshotWorkspace() (string, error) {
	base, err := runtimeDir()
	if err != nil {
		return "", fmt.Errorf("cannot locate snapshot workspace: %w", err)
	}
	dir := filepath.Join(base, "kmonad-device-manager-snapshots")
	if err := host.EnsurePrivateDirectory(dir); err != nil {
		return "", fmt.Errorf("cannot secure snapshot workspace: %w", err)
	}
	return dir, nil
}

func probeSnapshotWorkspace() error {
	path, err := createConfigSnapshot("probe", nil)
	if err != nil {
		return err
	}
	if err := removeConfigSnapshot(path); err != nil {
		return fmt.Errorf("cannot remove snapshot workspace probe: %w", err)
	}
	return nil
}

func createValidationSnapshot(data []byte) (string, error) {
	return createConfigSnapshot("candidate", data)
}

func createSnapshot(directory, pattern string, data []byte) (string, error) {
	file, err := os.CreateTemp(directory, pattern)
	if err != nil {
		return "", err
	}
	path := file.Name()
	remove := true
	defer func() {
		_ = file.Close()
		if remove {
			_ = os.Remove(path)
		}
	}()
	if _, err := file.Write(data); err != nil {
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Chmod(0o400); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	remove = false
	return path, nil
}

func removeConfigSnapshot(path string) error {
	if path == "" || !strings.HasPrefix(filepath.Base(path), configSnapshotPrefix) {
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func readFileLimited(path string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("configuration size limit must be positive")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	limit := maxBytes
	if limit < int64(^uint64(0)>>1) {
		limit++
	}
	var data []byte
	if info, err := file.Stat(); err == nil {
		if info.Size() > maxBytes {
			return nil, fmt.Errorf("configuration exceeds %d-byte limit", maxBytes)
		}
		// Leave room for an EOF probe. A changed size is only a hint:
		// continue reading growing files under the original limit.
		if size := info.Size(); size > 0 && size <= defaultMaxConfigBytes {
			// size <= maxBytes, so this read already respects the probe limit.
			data = make([]byte, size+1)
			n, err := io.ReadFull(file, data)
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return data[:n], nil
			}
			if err != nil {
				return nil, err
			}
		}
	}
	tail, err := io.ReadAll(io.LimitReader(file, limit-int64(len(data))))
	if err != nil {
		return nil, err
	}
	if int64(len(data))+int64(len(tail)) > maxBytes {
		return nil, fmt.Errorf("configuration exceeds %d-byte limit", maxBytes)
	}
	if data == nil {
		return tail, nil
	}
	return append(data, tail...), nil
}

func deviceFileFromData(data []byte) (string, error) {
	if host.Features().SharedSupervision {
		target, err := sharedInputFromData(data, host.KMonadForms())
		if err != nil {
			return "", fmt.Errorf("%w: %v", errSharedSelector, err)
		}
		return target, nil
	}
	// Match only the backend's exact selector, preserving later lexical errors.
	return quotedConfigArgument(data, "input", host.KMonadForms().ExactInput)
}

func quotedConfigArgument(data []byte, field, form string) (string, error) {
	var argument string
	matched := 0
	err := scanNative(data, field == "output", func(kind byte, symbol []byte, quoted string) bool {
		switch {
		case matched == 4:
			return true
		case kind == 's' && string(symbol) == field:
			matched = 1
		case matched == 1 && kind == '(':
			matched = 2
		case matched == 2 && kind == 's' && form != "" && string(symbol) == form:
			matched = 3
		case matched == 3 && kind == 'q':
			argument, matched = quoted, 4
			return true
		default:
			matched = 0
		}
		return false
	})
	if err != nil {
		return "", err
	}
	return argument, nil
}

var errSharedSelector = fmt.Errorf("invalid shared input")

// Accept only explicit native capture. A missing, malformed or foreign
// selector must never be broadened to the session-wide default.
func sharedInputFromData(data []byte, forms platform.KMonadForms) (string, error) {
	form := forms.SharedInput
	tokens, err := tokenizeNative(data, forms.SerialInput != "")
	if err != nil {
		return "", err
	}
	var target string
	depth := 0
	inConfig := false
	for i, t := range tokens {
		switch t.kind {
		case '(':
			if depth == 0 {
				inConfig = i+1 < len(tokens) && tokens[i+1].kind == 's' && tokens[i+1].value == "defcfg"
			}
			depth++
		case ')':
			depth--
		case 's':
			if depth != 1 || !inConfig || t.value != "input" {
				continue
			}
			if target != "" || i+3 >= len(tokens) || tokens[i+1].kind != '(' || tokens[i+2].kind != 's' {
				return "", fmt.Errorf("expected one native input")
			}
			if forms.SerialInput != "" && tokens[i+2].value == forms.SerialInput {
				if i+6 >= len(tokens) || tokens[i+3].kind != 's' || tokens[i+4].kind != 's' || tokens[i+5].kind != 'q' || tokens[i+6].kind != ')' {
					return "", fmt.Errorf("malformed serial input")
				}
				target, _, err = forms.SerialBinding(tokens[i+3].value, tokens[i+4].value, tokens[i+5].value)
				if err != nil {
					return "", err
				}
				continue
			}
			if tokens[i+2].value != form {
				return "", fmt.Errorf("expected one native %s input", form)
			}
			target = form
			end := i + 3
			if tokens[end].kind == 'q' {
				target, err = forms.SharedTarget("scope:product:" + tokens[end].value)
				if err != nil {
					return "", err
				}
				end++
			}
			if end >= len(tokens) || tokens[end].kind != ')' {
				return "", fmt.Errorf("unsupported shared input options")
			}
		}
	}
	if target == "" {
		return "", fmt.Errorf("missing native %s input", form)
	}
	return target, nil
}

func tokenizeConfig(data []byte) ([]configToken, error) {
	return tokenizeNative(data, false)
}

func tokenizeNative(data []byte, strict bool) ([]configToken, error) {
	tokens := make([]configToken, 0)
	err := scanNative(data, strict, func(kind byte, symbol []byte, value string) bool {
		if kind == 's' {
			value = string(symbol)
		}
		tokens = append(tokens, configToken{kind: kind, value: value})
		return false
	})
	if err != nil {
		return nil, err
	}
	return tokens, nil
}

var symbolDelimiter = [256]bool{'(': true, ')': true, ';': true, '\t': true, '\r': true, '\n': true, ' ': true}

// A true result from emit means only lexical errors matter from here on.
func scanConfig[T string | []byte](data T, emit func(byte, T, string) bool) error {
	return scanNative(data, false, emit)
}

func scanNative[T string | []byte](data T, strict bool, emit func(byte, T, string) bool) error {
	var empty T
	for i := 0; i < len(data); {
		if strict && i+1 < len(data) && string(data[i:i+2]) == "#|" {
			end := bytes.Index([]byte(data[i+2:]), []byte("|#"))
			if end < 0 {
				return fmt.Errorf("unterminated block comment")
			}
			i += end + 4
			continue
		}
		switch data[i] {
		case ';':
			if strict && (i+1 == len(data) || data[i+1] != ';') {
				emit('s', data[i:i+1], "")
				i++
				continue
			}
			for i < len(data) && data[i] != '\n' {
				i++
			}
		case ' ', '\t', '\r', '\n':
			i++
		case '(', ')':
			emit(data[i], empty, "")
			i++
		case '"':
			start := i
			closed := false
			i++
			for i < len(data) {
				if data[i] == '\\' {
					// Go and KMonad interpret numeric escapes differently.
					if strict && i+1 < len(data) && data[i+1] != '\\' && data[i+1] != '"' {
						return fmt.Errorf("unsupported escape in desktop configuration")
					}
					i += 2
					continue
				}
				if data[i] == '"' {
					i++
					value, err := strconv.Unquote(string(data[start:i]))
					if err != nil {
						return fmt.Errorf("invalid quoted string: %w", err)
					}
					// Only quoted strings can fail lexing. If another quote
					// exists, keep scanning with normal comment and token rules.
					if emit('q', empty, value) && bytes.IndexByte([]byte(data[i:]), '"') < 0 {
						return nil
					}
					closed = true
					break
				}
				i++
			}
			if !closed {
				return fmt.Errorf("unterminated quoted string")
			}
		default:
			start := i
			i++
			for i < len(data) && !symbolDelimiter[data[i]] {
				i++
			}
			emit('s', data[start:i], "")
		}
	}
	return nil
}

func deviceReady(path string) bool {
	availability, _, _ := configuredDeviceAvailability(path)
	return availability == DeviceConnected
}

func configuredDeviceAvailability(path string) (DeviceAvailability, ReasonCode, string) {
	return availabilityDetails(host.DeviceAvailability(path))
}

func availabilityDetails(availability platform.DeviceAvailability) (DeviceAvailability, ReasonCode, string) {
	switch availability {
	case platform.DeviceInaccessible:
		return DeviceInaccessible, ReasonDeviceInaccessible, "input device is inaccessible"
	case platform.DeviceUnsupported:
		return DeviceUnsupported, ReasonDeviceUnsupported, "input path is not a supported character device"
	case platform.DeviceDisconnected:
		return DeviceDisconnected, ReasonDeviceDisconnected, "input device is disconnected"
	default:
		return DeviceConnected, ReasonDeviceConnected, "input device is connected and accessible"
	}
}

func worldWritable(path string) (bool, error) {
	return host.WorldWritable(path)
}

func deviceID(path string) (string, error) {
	return host.DeviceID(path)
}

func fileSignature(path string) (platform.FileSignature, error) {
	return host.FileSignature(path)
}
