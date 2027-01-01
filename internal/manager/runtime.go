package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
)

func (m *manager) run(ctx context.Context, interval time.Duration) {
	m.runContext = ctx
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var watcher *fsnotify.Watcher
	var activation <-chan time.Time
	reconcile := true
	for {
		if watcher == nil {
			var err error
			watcher, err = newWatcher()
			if err == nil {
				m.refreshWatches(watcher)
			} else {
				logf("filesystem watcher unavailable; using polling only: %v", err)
			}
		}
		if reconcile {
			configs := m.reconcile(time.Now())
			if watcher != nil {
				m.refreshWatchesFromStatus(watcher, configs)
			}
		}
		m.markProgress()
		if len(m.pendingSettings) > 0 && activation == nil {
			activation = time.After(25 * time.Millisecond)
		}
		reconcile = true
		select {
		case <-ctx.Done():
			if watcher != nil {
				_ = watcher.Close()
			}
			return
		case <-activation:
			activation = nil
			reconcile = m.checkSettings(time.Now())
		case <-ticker.C:
		case <-m.runtimeUpdates:
			m.publishRuntime()
			reconcile = false
		case command := <-m.commands:
			next := m.executeCommand(command)
			reconcile = next == reconcileAfterCommand
			if next == refreshAfterReconcile && watcher != nil {
				m.refreshWatches(watcher)
			}
		case event, ok := <-watcherEvents(watcher):
			reconcile = !ok || m.relevantBatch(event, watcher.Events)
			if !ok {
				if watcher != nil {
					_ = watcher.Close()
				}
				watcher = nil
			}
		case watcherErr, ok := <-watcherErrors(watcher):
			if !ok {
				if watcher != nil {
					_ = watcher.Close()
				}
				watcher = nil
			} else if watcherErr != nil {
				logf("filesystem watcher error: %v", watcherErr)
				_ = watcher.Close()
				watcher = nil
			}
		}
	}
}

func (m *manager) relevantBatch(first fsnotify.Event, events <-chan fsnotify.Event) bool {
	// Keep device and directory events, including moves of the watched
	// directory itself. An editor's temporary file isn't a configuration.
	relevant := func(event fsnotify.Event) bool {
		return !m.configOnly || event.Name == m.configDir ||
			filepath.Dir(event.Name) != m.configDir || strings.HasSuffix(event.Name, ".kbd")
	}
	scan := relevant(first)
	// Bound the drain so a continuous writer can't starve the owner.
	for range len(events) {
		event, ok := <-events
		scan = scan || !ok || relevant(event)
	}
	if scan {
		return true
	}
	// A write through another name may affect a linked .kbd. Fall back to
	// a full scan on ambiguity, including broken links and inspection errors.
	entries, err := os.ReadDir(m.configDir)
	if err != nil {
		return true
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".kbd") {
			sig, err := fileSignature(filepath.Join(m.configDir, entry.Name()))
			if err != nil || entry.Type()&os.ModeSymlink != 0 || sig.MultipleLinks {
				return true
			}
		}
	}
	return false
}

func (m *manager) markProgress() {
	m.lastProgress.Store(time.Now().UnixNano())
}

func startMetricsServer(m *manager, address string) (*http.Server, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		m.metricsFailures.Add(1)
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", metricsHandler(m))
	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	m.metricsServerUp.Store(true)
	go func() {
		err := server.Serve(listener)
		m.metricsServerUp.Store(false)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.metricsFailures.Add(1)
			logf("metrics server stopped unexpectedly: %v", err)
		}
	}()
	return server, nil
}

func metricsHandler(m *manager) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		writePrometheusCounter(w, "kmonad_manager_reconciles_total", "Total manager reconciliation cycles.", m.reconciles.Load())
		writePrometheusCounter(w, "kmonad_manager_process_starts_total", "Total KMonad process starts.", m.starts.Load())
		writePrometheusCounter(w, "kmonad_manager_failures_total", "Total manager-supervision failures.", m.failures.Load())
		writePrometheusCounter(w, "kmonad_manager_process_stops_total", "Total KMonad process stops.", m.stops.Load())
		up := 0
		if m.metricsServerUp.Load() {
			up = 1
		}
		writePrometheusGauge(w, "kmonad_manager_metrics_server_up", "Whether the manager metrics server is accepting requests.", uint64(up))
		writePrometheusCounter(w, "kmonad_manager_metrics_server_failures_total", "Total metrics-server failures.", m.metricsFailures.Load())
		writePrometheusCounter(w, "kmonad_manager_status_write_failures_total", "Total manager status-write failures.", m.statusFailures.Load())
		writePrometheusGauge(w, "kmonad_manager_public_state_revision", "Latest public manager state revision.", m.publicStateRevision.Load())
		fmt.Fprint(w, "# HELP kmonad_manager_public_events_total Total public manager transition events by stable event type.\n# TYPE kmonad_manager_public_events_total counter\n")
		for index, eventType := range publicEventMetricTypes {
			fmt.Fprintf(w, "kmonad_manager_public_events_total{event_type=%q} %d\n", eventType, m.publicEvents[index].Load())
		}
	}
}

func writePrometheusCounter(w io.Writer, name, help string, value uint64) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n%s %d\n", name, help, name, name, value)
}

func writePrometheusGauge(w io.Writer, name, help string, value uint64) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n%s %d\n", name, help, name, name, value)
}

func serviceWatchdog(ctx context.Context, lastProgress *atomic.Int64) {
	watchdogPeriod := host.WatchdogInterval()
	if watchdogPeriod <= 0 {
		return
	}
	interval := watchdogPeriod / 2
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			progressAt := time.Unix(0, lastProgress.Load())
			if time.Since(progressAt) <= watchdogPeriod {
				host.NotifyProgress()
			}
		}
	}
}

func watcherEvents(watcher *fsnotify.Watcher) <-chan fsnotify.Event {
	if watcher == nil {
		return nil
	}
	return watcher.Events
}

func watcherErrors(watcher *fsnotify.Watcher) <-chan error {
	if watcher == nil {
		return nil
	}
	return watcher.Errors
}

func (m *manager) refreshWatches(watcher *fsnotify.Watcher) {
	m.refreshWatchesFromStatus(watcher, nil)
}

func (m *manager) refreshWatchesFromStatus(watcher *fsnotify.Watcher, status []statusConfig) {
	if m.watchPaths == nil {
		m.watchPaths = make(map[string]struct{})
	}
	// A replacement watcher starts empty. Inotify can also drop watches
	// itself when a directory is moved or deleted between polls.
	clear(m.watchPaths)
	for _, path := range watcher.WatchList() {
		m.watchPaths[path] = struct{}{}
	}
	desired := map[string]struct{}{}
	if status != nil {
		for _, item := range status {
			if item.Device != "" && host.Features().DeviceFile {
				desired[filepath.Dir(item.Device)] = struct{}{}
			}
		}
	} else if inputs, err := m.configurationInputs(); err == nil && host.Features().DeviceFile {
		for _, config := range inputs.paths {
			if input := inputs.read(config, nil); input.err == nil && input.device != "" {
				desired[filepath.Dir(input.device)] = struct{}{}
			}
		}
	}
	_, alsoDeviceDir := desired[m.configDir]
	m.configOnly = host.Features().DeviceFile && !alsoDeviceDir && status != nil
	if m.configDir != "" {
		desired[filepath.Clean(m.configDir)] = struct{}{}
	}
	for path := range m.watchPaths {
		if _, wanted := desired[path]; !wanted {
			_ = watcher.Remove(path)
			delete(m.watchPaths, path)
			continue
		}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			_ = watcher.Remove(path)
			delete(m.watchPaths, path)
		}
	}
	for path := range desired {
		if _, watched := m.watchPaths[path]; watched {
			continue
		}
		if err := watcher.Add(path); err != nil {
			if !os.IsNotExist(err) {
				logf("cannot watch %s: %v", path, err)
			}
			continue
		}
		m.watchPaths[path] = struct{}{}
	}
}
