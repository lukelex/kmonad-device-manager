package manager

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

type countingSystem struct {
	platform.System
	probes, checks int
}

func (s *countingSystem) DeviceAvailability(path string) platform.DeviceAvailability {
	s.probes++
	return s.System.DeviceAvailability(path)
}

func (s *countingSystem) ProcessResponsive(pid int) bool {
	s.checks++
	return s.System.ProcessResponsive(pid)
}

func TestIdleObservationsExpireAfterReporting(t *testing.T) {
	system := &countingSystem{System: host}
	host = system
	t.Cleanup(func() { host = system.System })
	f := newIdleFixture(t, 1, false)
	f.reconcile(time.Now())
	system.probes, system.checks = 0, 0
	for range 3 {
		status := f.reconcile(time.Now())
		if len(status) != 2 || !status[0].Healthy || !status[0].Connected || status[1].Connected || f.observations != nil {
			t.Fatal("unexpected idle report or retained observations")
		}
	}
	if system.probes != 6 || system.checks != 3 || f.validations(t) != 1 || f.starts.Load() != 1 || f.scans.Load() != 4 {
		t.Fatalf("probes=%d health=%d validations=%d starts=%d discovery=%d", system.probes, system.checks, f.validations(t), f.starts.Load(), f.scans.Load())
	}
	f.snapshot()
	if system.checks != 4 {
		t.Fatal("API snapshot reused a previous pass's health check")
	}

	// A missed event with unchanged size and mtime must still be detected.
	path := filepath.Join(f.configDir, "0.kbd")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-2] = 'z'
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	f.reconcile(time.Now())
	if f.validations(t) != 2 || f.starts.Load() != 2 {
		t.Fatal("missed same-size edit or failed to validate replacement")
	}
}

func TestIdleQueuedBatch(t *testing.T) {
	f := newIdleFixture(t, 1, false)
	original := newWatcher
	t.Cleanup(func() { newWatcher = original })
	w, err := original()
	if err != nil {
		t.Fatal(err)
	}
	newWatcher = func() (*fsnotify.Watcher, error) { return w, nil }
	// Fill the queue before the owner selects. The first event is unrelated.
	w.Events <- fsnotify.Event{Name: filepath.Join(f.configDir, "draft")}
	for range 32 {
		w.Events <- fsnotify.Event{Name: filepath.Join(f.configDir, "0.kbd"), Op: fsnotify.Write}
	}
	ctx := startIdleOwner(t, f, time.Hour)
	waitFor(t, func() bool { return len(w.Events) == 0 })
	barrier(t, ctx, f.manager)
	if f.reconciles.Load() != 2 || f.validations(t) != 1 {
		t.Fatal("expected startup and one scan of the queued burst")
	}
	w.Events <- fsnotify.Event{Name: filepath.Join(f.configDir, "draft")}
	waitFor(t, func() bool { return len(w.Events) == 0 })
	barrier(t, ctx, f.manager)
	if f.reconciles.Load() != 2 {
		t.Fatal("unrelated file caused another scan")
	}
}

func TestIdleLinkedInputsAndSharedWatchDirectory(t *testing.T) {
	// With a relative "." config directory its parent is also ".".
	relative := &manager{configDir: ".", configOnly: true}
	if !relative.relevantBatch(fsnotify.Event{Name: ".", Op: fsnotify.Chmod}, nil) {
		t.Fatal("ignored permission change on the configuration directory")
	}
	f := newIdleFixture(t, 1, false)
	w, err := newWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	f.refreshWatchesFromStatus(w, f.reconcile(time.Now()))
	alias := filepath.Join(f.configDir, "other")
	event := fsnotify.Event{Name: alias, Op: fsnotify.Write}
	if err := os.Link(filepath.Join(f.configDir, "0.kbd"), alias); err != nil {
		t.Fatal(err)
	}
	if !f.relevantBatch(event, nil) {
		t.Fatal("ignored write to another hard link")
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.configDir, "link.kbd")
	if err := os.Symlink(alias, link); err != nil {
		t.Fatal(err)
	}
	if !f.relevantBatch(event, nil) {
		t.Fatal("ignored possible symlink target")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	f.refreshWatchesFromStatus(w, []statusConfig{{Device: alias}})
	if !f.relevantBatch(event, nil) {
		t.Fatal("ignored co-located device")
	}
}

func TestIdleWatcherActuallyRecovers(t *testing.T) {
	f := newIdleFixture(t, 1, false)
	original := newWatcher
	t.Cleanup(func() { newWatcher = original })
	created := make(chan *fsnotify.Watcher, 2)
	newWatcher = func() (*fsnotify.Watcher, error) {
		w, err := original()
		if err == nil {
			created <- w
		}
		return w, err
	}
	ctx := startIdleOwner(t, f, time.Hour)
	first := <-created
	start := time.Now()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case replacement := <-created:
		barrier(t, ctx, f.manager)
		paths := replacement.WatchList()
		if !slices.Contains(paths, f.nodes) || !slices.Contains(paths, f.configDir) {
			t.Fatalf("replacement watches: %v", paths)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watcher was not recreated")
	}
	t.Logf("watcher restored in %v", time.Since(start))
	node := filepath.Join(f.nodes, "event1")
	if err := os.Symlink("/dev/zero", node); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return f.starts.Load() == 2 })
	if err := os.Remove(node); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return f.stops.Load() == 1 })
}

func TestIdleChildExitStillBacksOff(t *testing.T) {
	f := newIdleFixture(t, 1, false)
	f.reconcile(time.Now())
	cfg := filepath.Join(f.configDir, "0.kbd")
	state := f.states[cfg]
	process := state.process
	signalProcess(process, platform.SignalKill)
	select {
	case <-process.done:
	case <-time.After(2 * time.Second):
		t.Fatal("fixture did not exit")
	}
	now := time.Now()
	f.reconcile(now)
	if state.process != nil || !state.retryAfter.After(now) {
		t.Fatal("missing failure backoff")
	}
	f.reconcile(state.retryAfter.Add(-time.Nanosecond))
	if f.starts.Load() != 1 {
		t.Fatal("retried early")
	}
	f.reconcile(state.retryAfter)
	if f.starts.Load() != 2 || f.validations(t) != 2 {
		t.Fatal("did not validate and recover the child")
	}
}

func TestIdleHealthReportingDoesNotAllocate(t *testing.T) {
	process := &processState{done: make(chan struct{})}
	m := &manager{observations: map[string]configObservation{
		"board": {healthy: true, process: process},
	}}
	allocations := testing.AllocsPerRun(100, func() {
		if !m.reportedHealthy("board", process) {
			t.Fatal("lost health observation")
		}
	})
	if allocations != 0 {
		t.Fatalf("reporting a checked process allocated %.0f times", allocations)
	}
	close(process.done)
	if m.reportedHealthy("board", process) || m.reportedHealthy("board", &processState{}) {
		t.Fatal("stale observation used for exited or replaced process")
	}
}

func TestIdleSubscriptionDoesNotReconcile(t *testing.T) {
	f := newIdleFixture(t, 0, false)
	ctx := startIdleOwner(t, f, time.Hour)
	path := filepath.Join(filepath.Dir(f.statusPath), "api.sock")
	server, err := startAPIServer(path, "fixture", f.manager)
	if err != nil {
		t.Fatal(err)
	}
	go server.run(ctx)
	t.Cleanup(func() { server.Close(); <-server.finished })
	reader, conn := dialAPI(t, path)
	for _, request := range []string{
		`{"type":"request","id":"hello","method":"session.hello","params":{"supported_versions":[1]}}`,
		`{"type":"request","id":"subscribe","method":"events.subscribe","params":{}}`,
	} {
		writeAPIRequest(t, conn, request)
		if r := readAPIResponse(t, reader); r.Error != nil {
			t.Fatal(r.Error)
		}
	}
	conn.Close()
	waitFor(t, func() bool {
		reply := f.submitCommand(ctx, func(_ context.Context, m *manager) commandResult {
			return commandResult{result: len(m.eventSubscribers), followUp: noFollowUp}
		})
		return reply.result == 0
	})
	if f.reconciles.Load() != 1 {
		t.Fatal("subscription lifecycle triggered a full scan")
	}
}

func TestAPIFrameBoundaries(t *testing.T) {
	limit := strings.Repeat("a", apiFrameLimit)
	frames := apiFrames(strings.NewReader("hello\r\n" + limit + "\npartial"))
	if !frames.Scan() || frames.Text() != "hello" || !frames.Scan() || frames.Text() != limit || frames.Scan() {
		t.Fatal("expected exactly two complete frames")
	}
	for _, data := range []string{limit + "b\n", limit + "\r\n", limit + "b"} {
		frames = apiFrames(strings.NewReader(data))
		if frames.Scan() || frames.Err() == nil {
			t.Fatal("accepted oversized frame")
		}
	}
}
