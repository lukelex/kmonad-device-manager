package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func canSupervise() bool { return host.Supported() || host.Features().SharedSupervision }

func runService(ctx context.Context, jsonOutput bool, buildVersion string) int {
	if jsonOutput {
		_ = os.Setenv("KMONAD_LOG_FORMAT", "json")
	}
	if !canSupervise() {
		writeCLIError(os.Stderr, jsonOutput, "unsupported_platform", "KMonad Device Manager requires Linux with the evdev backend")
		return 2
	}
	s := loadSettings()
	if err := validateSettings(s); err != nil {
		writeCLIError(os.Stderr, jsonOutput, "invalid_settings", err.Error())
		return 2
	}
	if !host.KMonadAvailable(s.kmonadCommand) {
		if _, source := host.Engine(); source == "bundled" {
			writeCLIError(os.Stderr, jsonOutput, "engine_unavailable", "Bundled KMonad is missing, not executable or failed integrity verification; reinstall the manager package")
			return 127
		}
		writeCLIError(os.Stderr, jsonOutput, "kmonad_not_found", "KMonad is not installed or is not on PATH; install KMonad from https://github.com/kmonad/kmonad, then restart this service")
		return 127
	}
	if _, source := host.Engine(); host.HasBundledEngine() && source == "override" {
		if info := probeKMonadInfo(ctx, s.kmonadCommand); info.Compatibility != KMonadCompatibilityCompatible {
			writeCLIError(os.Stderr, jsonOutput, "incompatible_engine", info.Reason)
			return 127
		}
	}
	if err := probeSnapshotWorkspace(); err != nil {
		writeCLIError(os.Stderr, jsonOutput, "snapshot_workspace_unavailable", err.Error())
		return 1
	}
	lock, lockPath, err := acquireLock()
	if err != nil {
		if errors.Is(err, errLockHeld) {
			writeCLIError(os.Stderr, jsonOutput, "lock_held", "another instance is already running")
		} else {
			writeCLIError(os.Stderr, jsonOutput, "lock_failed", fmt.Sprintf("cannot acquire single-instance lock: %v", err))
		}
		return 1
	}
	defer releaseLock(lock)

	statusPath := filepath.Join(filepath.Dir(lockPath), "status.json")
	previousStatus := readStatusFile(statusPath)
	recoverOwnedProcesses(statusPath, s.kmonadCommand)
	m := &manager{
		configDir: s.configDir, kmonadCommand: s.kmonadCommand,
		stopTimeout: s.stopTimeout, dryRunTimeout: s.dryRunTimeout, watchdogTimeout: s.watchdogTimeout,
		resourcePolicy: s.resourcePolicy,
		maxConfigs:     s.maxConfigs, maxConfigBytes: s.maxConfigBytes, watchPaths: make(map[string]struct{}),
		statusPath: statusPath, states: make(map[string]*configState), duplicates: make(map[string]string),
		runtimeUpdates: make(chan struct{}, 1),
		commands:       make(chan managerCommand, managerCommandQueueSize),
		devices:        make(map[string]Device), deviceRegistryPath: filepath.Join(filepath.Dir(statusPath), "devices.json"),
		operations:       make(map[string]Operation),
		managedConfigs:   make(map[string]managedConfiguration),
		prevalidated:     make(map[string]*validatedConfig),
		managedTampered:  make(map[string]bool),
		externalConfigs:  make(map[string]externalConfiguration),
		eventSubscribers: make(map[uint64]*eventSubscriber),
	}
	m.loadDeviceRegistry()
	m.probeKMonadVersion(ctx)
	if base, stateErr := stateDir(); stateErr != nil {
		logf("managed configuration storage unavailable: %v", stateErr)
	} else if stateErr := m.openManagedConfigurationStore(base); stateErr != nil {
		logf("managed configuration storage unavailable: %v", stateErr)
	} else {
		m.loadExternalConfigurationRegistry()
	}
	m.markProgress()
	m.restoreBackoff(previousStatus)
	defer m.cleanup()
	if apiSocketPath, err := host.APISocketPath(); err != nil {
		logf("API listener unavailable: %v", err)
	} else {
		go serveAPISocket(ctx, apiSocketPath, buildVersion, m)
	}
	host.NotifyReady()
	go serviceWatchdog(ctx, &m.lastProgress)
	if s.metricsAddr != "" {
		server, err := startMetricsServer(m, s.metricsAddr)
		if err != nil {
			logf("metrics server unavailable: %v", err)
		} else {
			defer server.Shutdown(context.Background())
		}
	}
	m.run(ctx, s.pollInterval)
	return 0
}
