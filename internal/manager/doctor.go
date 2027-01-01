package manager

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type doctorOutput struct {
	failures int
	waiting  int
	json     bool
	checks   []Diagnostic
	green    string
	red      string
	yellow   string
	reset    string
}

type doctorReport struct {
	Command   string       `json:"command"`
	ConfigDir string       `json:"config_dir"`
	Healthy   bool         `json:"healthy"`
	Failures  int          `json:"failures"`
	Waiting   int          `json:"waiting"`
	Checks    []Diagnostic `json:"checks"`
}

func newDoctorOutput(jsonOutput bool) *doctorOutput {
	d := &doctorOutput{json: jsonOutput}
	if !jsonOutput && (os.Getenv("KMONAD_DOCTOR_COLOR") == "always" || (os.Getenv("KMONAD_DOCTOR_COLOR") != "never" && isTerminal(os.Stdout))) {
		d.green, d.red, d.yellow, d.reset = "\033[32m", "\033[31m", "\033[33m", "\033[0m"
	}
	return d
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (d *doctorOutput) ok(message string) {
	d.add(Diagnostic{ID: doctorDiagnosticID(message), Severity: DiagnosticOK, ReasonCode: ReasonCapabilityAvailable, Summary: message, Remediation: "No action is required."})
}
func (d *doctorOutput) wait(message string) {
	d.add(Diagnostic{ID: doctorDiagnosticID(message), Severity: DiagnosticTemporary, ReasonCode: ReasonRuntimeWaitingForDevice, Summary: message, Remediation: "Wait for the temporary condition to recover, then run doctor again."})
}
func (d *doctorOutput) bad(message string) {
	d.add(Diagnostic{ID: doctorDiagnosticID(message), Severity: DiagnosticError, ReasonCode: ReasonDependencyUnavailable, Summary: message, Remediation: "Correct the reported prerequisite, then run doctor again."})
}

func (d *doctorOutput) add(diagnostic Diagnostic) {
	switch diagnostic.Severity {
	case DiagnosticError:
		d.failures++
	case DiagnosticTemporary:
		d.waiting++
	}
	d.checks = append(d.checks, diagnostic)
	if d.json {
		return
	}
	switch diagnostic.Severity {
	case DiagnosticOK:
		fmt.Fprintf(os.Stdout, "%s[ok]%s %s\n", d.green, d.reset, diagnostic.Summary)
	case DiagnosticTemporary:
		fmt.Fprintf(os.Stdout, "%s[wait]%s %s\n", d.yellow, d.reset, diagnostic.Summary)
	case DiagnosticWarning:
		fmt.Fprintf(os.Stdout, "%s[warn]%s %s\n", d.yellow, d.reset, diagnostic.Summary)
	default:
		fmt.Fprintf(os.Stdout, "%s[bad]%s %s\n", d.red, d.reset, diagnostic.Summary)
	}
}

func doctorDiagnosticID(summary string) string {
	digest := sha256.Sum256([]byte(summary))
	return fmt.Sprintf("doctor.%x", digest[:8])
}

func (d *doctorOutput) finish(configDir string) int {
	if d.json {
		report := doctorReport{
			Command:   "doctor",
			ConfigDir: configDir,
			Healthy:   d.failures == 0,
			Failures:  d.failures,
			Waiting:   d.waiting,
			Checks:    d.checks,
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			return 1
		}
	}
	if d.failures > 255 {
		return 255
	}
	return d.failures
}

func doctor(s settings, jsonOutput bool) int {
	d := newDoctorOutput(jsonOutput)
	if !jsonOutput {
		fmt.Fprintln(os.Stdout, "KMonad Device Manager doctor")
		fmt.Fprintf(os.Stdout, "Configuration directory: %s\n", s.configDir)
	}
	if !canSupervise() {
		d.add(Diagnostic{ID: "doctor.platform", Severity: DiagnosticError, ReasonCode: ReasonPlatformUnsupported, Summary: fmt.Sprintf("Platform: %s/%s is unsupported; Linux evdev is required", host.Platform(), host.Backend()), Remediation: "Run KMonad Device Manager on Linux with the evdev backend."})
		return d.finish(s.configDir)
	}

	_, source := host.Engine()
	if source == "bundled" && host.SystemKMonadAvailable() {
		d.ok("System KMonad: found on PATH, not selected")
	}
	if host.KMonadAvailable(s.kmonadCommand) {
		d.ok("KMonad: available (" + source + ")")
		diagnostic := kmonadDiagnostic(probeKMonadInfo(context.Background(), s.kmonadCommand))
		diagnostic.ID = "doctor.kmonad.version"
		d.add(diagnostic)
	} else if source == "bundled" {
		d.bad("KMonad: bundled engine missing or failed integrity verification; reinstall the manager package")
	} else {
		d.bad("KMonad: not found on PATH")
	}
	if s.pollInterval == 0 {
		d.bad(fmt.Sprintf("Poll interval: '%s' is invalid", s.pollIntervalRaw))
	} else {
		d.ok(fmt.Sprintf("Poll interval: %ss", s.pollIntervalRaw))
	}
	if s.stopTimeout == 0 {
		d.bad(fmt.Sprintf("Stop timeout: '%s' is invalid", s.stopTimeoutRaw))
	} else {
		d.ok(fmt.Sprintf("Stop timeout: %ss", s.stopTimeoutRaw))
	}
	if s.dryRunTimeout == 0 {
		d.bad(fmt.Sprintf("Dry-run timeout: '%s' is invalid", s.dryRunTimeoutRaw))
	} else {
		d.ok(fmt.Sprintf("Dry-run timeout: %ss", s.dryRunTimeoutRaw))
	}
	if s.maxConfigs == 0 {
		d.bad(fmt.Sprintf("Configuration limit: '%s' is invalid", s.maxConfigsRaw))
	} else {
		d.ok(fmt.Sprintf("Configuration limit: %s", s.maxConfigsRaw))
	}
	if s.maxConfigBytes == 0 {
		d.bad(fmt.Sprintf("Configuration size limit: '%s' is invalid", s.maxConfigBytesRaw))
	} else {
		d.ok(fmt.Sprintf("Configuration size limit: %s bytes", s.maxConfigBytesRaw))
	}
	if s.watchdogTimeout == 0 {
		d.bad(fmt.Sprintf("Watchdog timeout: '%s' is invalid", s.watchdogTimeoutRaw))
	} else {
		d.ok(fmt.Sprintf("Watchdog timeout: %ss", s.watchdogTimeoutRaw))
	}
	for _, check := range host.Readiness() {
		if check.Ready {
			d.ok(check.Summary)
		} else {
			d.bad(check.Summary)
		}
	}

	if err := probeSnapshotWorkspace(); err != nil {
		d.bad(err.Error())
	}
	var live *statusFile
	if base, err := runtimeDir(); err == nil {
		live = readStatusFile(filepath.Join(base, "status.json"))
	}
	if live != nil && live.ProcessStart != 0 && processStartTime(live.PID) == live.ProcessStart {
		for _, config := range live.Configurations {
			d.checkEngine(config)
			if config.FailureReason != "" {
				d.bad(fmt.Sprintf("Live manager: %s: %s", config.Name, config.FailureReason))
			}
		}
	} else {
		d.add(Diagnostic{ID: "doctor.local_context", Severity: DiagnosticWarning, ReasonCode: ReasonDependencyUnavailable, Summary: "Live manager status unavailable; local checks run outside the service sandbox.", Remediation: "Inspect the user service journal for startup errors."})
	}
	entries, err := os.ReadDir(s.configDir)
	if err != nil {
		d.bad("Configuration directory does not exist")
	} else {
		if unsafe, securityErr := worldWritable(s.configDir); securityErr == nil && unsafe {
			d.bad("Configuration directory is writable by other users")
		} else {
			d.ok("Configuration directory exists")
		}
		configs := make([]string, 0)
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".kbd") {
				configs = append(configs, filepath.Join(s.configDir, entry.Name()))
			}
		}
		sort.Strings(configs)
		var targets []string
		if len(configs) == 0 {
			d.bad("Configuration files: no .kbd files found")
		}
		for _, config := range configs {
			device, readErr := readDeviceFileWithLimit(config, s.maxConfigBytes)
			name := filepath.Base(config)
			if unsafe, securityErr := worldWritable(config); securityErr == nil && unsafe {
				d.bad(fmt.Sprintf("Configuration %s: writable by other users", name))
			}
			if readErr != nil {
				d.bad(fmt.Sprintf("Configuration %s: cannot read configuration: %v", config, readErr))
				continue
			}
			if host.Features().SharedSupervision {
				for _, target := range targets {
					if desktopOverlap(target, device) {
						d.bad(fmt.Sprintf("Configuration %s: keyboard capture overlaps another file", name))
						break
					}
				}
				targets = append(targets, device)
			}
			if device == "" {
				d.bad(fmt.Sprintf("Configuration %s: no supported keyboard input", name))
			} else if availability, _, reason := configuredDeviceAvailability(device); availability == DeviceDisconnected {
				d.wait(fmt.Sprintf("Input %s: %s", name, reason))
			} else if availability != DeviceConnected {
				d.bad(fmt.Sprintf("Input %s: %s", name, reason))
			} else {
				d.ok(fmt.Sprintf("Input %s: %s", name, device))
			}
			if host.KMonadAvailable(s.kmonadCommand) {
				if err := dryRunContextWithWriters(context.Background(), s.kmonadCommand, s.dryRunTimeout, config, io.Discard, io.Discard); err == nil {
					d.ok(fmt.Sprintf("Configuration %s: parses successfully", name))
				} else {
					d.bad(fmt.Sprintf("Configuration %s: KMonad validation failed", name))
				}
			}
		}
	}

	if available, enabled, active := host.UserServiceStatus("kmonad-device-manager.service"); !available {
		d.bad("Service check: user service manager unavailable")
	} else {
		if enabled {
			d.ok("Service: enabled")
		} else {
			d.bad("Service: not enabled")
		}
		if active {
			d.ok("Service: active")
		} else {
			d.bad("Service: inactive")
		}
	}
	return d.finish(s.configDir)
}

type engineOutcome string

const (
	engineFailed      engineOutcome = "failed"
	engineUnavailable engineOutcome = "unavailable"
	reloadRejected    engineOutcome = "validation rejected"
	reloadFallback    engineOutcome = "restart fallback"
	reloadApplied     engineOutcome = "reloaded"
)

func (o engineOutcome) failure() bool {
	switch o {
	case engineFailed, engineUnavailable, reloadRejected:
		return true
	}
	return false
}

type engineHealth struct {
	Control     engineOutcome `json:"control,omitempty"`
	Reporter    engineOutcome `json:"reporter,omitempty"`
	Persistence engineOutcome `json:"persistence,omitempty"`
	Reload      engineOutcome `json:"last_reload,omitempty"`
}

func (s *configState) engineHealth() engineHealth {
	h := engineHealth{Reload: s.lastReload}
	if s.persistenceFailed {
		h.Persistence = engineFailed
	}
	if s.process == nil {
		return h
	}
	c := s.process.control
	if c == nil {
		h.Control = "inactive"
		if s.process.controlUnavailable {
			h.Control = engineUnavailable
		}
		return h
	}
	h.Control = "connected"
	if c.failed.Load() {
		h.Control = engineFailed
	}
	if c.reporting() {
		h.Reporter = "running"
		if !c.sourcesReady() || c.reporterStopped.Load() || c.failed.Load() {
			h.Reporter = engineFailed
		}
	}
	if c.persistence != nil {
		h.Persistence = "enabled"
		if c.persistence.failed.Load() {
			h.Persistence = engineFailed
		}
	}
	return h
}

func (d *doctorOutput) checkEngine(config statusConfig) {
	h := config.Engine
	for _, item := range []struct {
		name  string
		value engineOutcome
		fix   string
	}{
		{"control", h.Control, "Check engine --control support and the service journal."},
		{"reporter", h.Reporter, "Check the compositor socket, mouse access or configured reporter."},
		{"persistence", h.Persistence, "Check state directory permissions and the saved state file with the service stopped."},
		{"reload", h.Reload, "Inspect the layout and KMonad validation log."},
	} {
		if item.value == "" {
			continue
		}
		summary := fmt.Sprintf("%s: %s: %s", config.Name, item.name, item.value)
		if item.value.failure() {
			d.add(Diagnostic{ID: doctorDiagnosticID(summary), Severity: DiagnosticError, ReasonCode: ReasonRuntimeProcessUnhealthy, Summary: summary, Remediation: item.fix})
		} else {
			d.ok(summary)
		}
	}
}
