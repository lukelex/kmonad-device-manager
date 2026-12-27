package manager

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/lukelex/kmonad-device-manager/internal/platform"
	"github.com/lukelex/kmonad-device-manager/tests/idle"
)

var (
	idleDuration    = flag.Duration("idle.duration", 0, "opt in to a timed owner-loop sample")
	idlePoll        = flag.Duration("idle.poll", 2*time.Second, "reconciliation interval")
	idleBoards      = flag.Int("idle.boards", 1, "connected fake devices (0, 1 or 2)")
	idleSubscribers = flag.Int("idle.subscribers", 0, "passive event subscriptions")
	idleDiscovery   = flag.Bool("idle.discovery", false, "include host keyboard enumeration (open/close only; no read or grab)")
)

type idleFixture struct {
	*manager
	nodes, fifo, checks string
	scans               atomic.Uint64
}

func newIdleFixture(t testing.TB, boards int, discovery bool) *idleFixture {
	t.Helper()
	if boards < 0 || boards > 2 {
		t.Fatal("expected 0 to 2 boards")
	}
	work := t.TempDir()
	if err := os.Chmod(work, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", work)
	t.Setenv("KMONAD_LOG_FORMAT", "")
	// A blocking FIFO reader costs no periodic subprocesses or timers.
	f := &idleFixture{nodes: t.TempDir(), fifo: filepath.Join(work, "traffic"), checks: filepath.Join(work, "checks")}
	if err := exec.Command("mkfifo", f.fifo).Run(); err != nil {
		t.Fatal(err)
	}
	cmd := filepath.Join(work, "fake")
	t.Setenv("IDLE_WORK", work)
	if err := os.WriteFile(cmd, []byte(`#!/bin/sh
if [ "$1" = --dry-run ]; then
  echo x >> "$IDLE_WORK/checks"
  exit 0
fi
while read -r line; do :; done <> "$IDLE_WORK/traffic"
`), 0700); err != nil {
		t.Fatal(err)
	}
	f.manager = &manager{
		configDir: t.TempDir(), kmonadCommand: cmd, stopTimeout: time.Second, dryRunTimeout: 5 * time.Second, watchdogTimeout: time.Minute,
		maxConfigs: 128, maxConfigBytes: defaultMaxConfigBytes,
		statusPath: filepath.Join(work, "status.json"), deviceRegistryPath: filepath.Join(work, "devices.json"), externalRegistryPath: filepath.Join(work, "external.json"),
		states: make(map[string]*configState), duplicates: make(map[string]string), commands: make(chan managerCommand, managerCommandQueueSize),
	}
	var devices []platform.KeyboardDevice
	for i, target := range []string{"/dev/null", "/dev/zero"} {
		node := filepath.Join(f.nodes, fmt.Sprintf("event%d", i))
		if i < boards {
			if err := os.Symlink(target, node); err != nil {
				t.Fatal(err)
			}
			devices = append(devices, platform.KeyboardDevice{NodePath: node, Identity: node, DisplayName: "fixture"})
		}
		data := fmt.Sprintf(`(defcfg input (device-file %q) output (uinput-sink "fixture"))`, node) + strings.Repeat("\n(deflayer base a b c d e f g h)", 96)
		if err := os.WriteFile(filepath.Join(f.configDir, fmt.Sprintf("%d.kbd", i)), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	oldList, oldLog := listKeyboards, logOutput
	t.Cleanup(func() { listKeyboards, logOutput = oldList, oldLog })
	logOutput = io.Discard
	listKeyboards = func() ([]platform.KeyboardDevice, error) {
		f.scans.Add(1)
		if discovery {
			return oldList()
		}
		return devices, nil
	}
	t.Cleanup(f.cleanup)
	return f
}

func (f *idleFixture) validations(t testing.TB) int64 {
	info, err := os.Stat(f.checks)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return info.Size() / 2
}

func BenchmarkIdle(b *testing.B) {
	f := newIdleFixture(b, *idleBoards, *idleDiscovery)
	status := f.reconcile(time.Now())
	if f.starts.Load() != uint64(*idleBoards) {
		b.Fatal("fixture failed to start")
	}
	w, err := fsnotify.NewBufferedWatcher(64)
	if err != nil {
		b.Fatal(err)
	}
	defer w.Close()
	f.refreshWatchesFromStatus(w, status)
	for _, stage := range []struct {
		name string
		run  func()
	}{
		{"cycle", func() { f.refreshWatchesFromStatus(w, f.reconcile(time.Now())) }},
		{"inventory", f.refreshInventory},
		{"discovery", func() { _, _ = discoverKeyboardDevices() }},
		{"status", func() { f.writeStatus() }},
		{"public", func() { f.refreshPublicState() }},
		{"watches", func() { f.refreshWatchesFromStatus(w, status) }},
		{"health", func() {
			for path, s := range f.states {
				if !f.processHealthy(path, s.process) {
					b.Fatal("unhealthy fixture")
				}
			}
		}},
		{"snapshot", func() { f.snapshot() }},
	} {
		b.Run(stage.name, func(b *testing.B) {
			b.ReportAllocs()
			before := f.scans.Load()
			for b.Loop() {
				stage.run()
			}
			b.ReportMetric(float64(f.scans.Load()-before)/float64(b.N), "scans/op")
		})
	}
	if f.validations(b) != int64(*idleBoards) {
		b.Fatal("unexpected revalidation")
	}
}

func TestIdleSample(t *testing.T) {
	if *idleDuration <= 0 {
		t.Skip("use -idle.duration")
	}
	f := newIdleFixture(t, *idleBoards, *idleDiscovery)
	f.reconcile(time.Now())
	for range *idleSubscribers {
		f.subscribeEvents(eventsSubscribeParams{})
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.run(ctx, *idlePoll) }()
	defer func() { cancel(); <-done }()
	time.Sleep(3 * time.Second)
	if f.starts.Load() != uint64(*idleBoards) {
		t.Fatal("fixture failed to start")
	}
	checks, starts, scans, cycles := f.validations(t), f.starts.Load(), f.scans.Load(), f.reconciles.Load()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	g := runtime.NumGoroutine()
	start := time.Now()
	x := idle.Usage()
	time.Sleep(*idleDuration)
	y := idle.Usage()
	elapsed := time.Since(start)
	runtime.ReadMemStats(&b)
	user, sys := y.Utime.Nano()-x.Utime.Nano(), y.Stime.Nano()-x.Stime.Nano()
	t.Logf("pid=%d elapsed=%v poll=%v boards=%d subscribers=%d cpu_pct=%.5f user_ms=%.3f sys_ms=%.3f vcs=%d ivcs=%d allocs=%d bytes=%d B/s=%.0f gc=%d goroutines=%d->%d heap=%d->%d reconciles=%d scans=%d validations=%d starts=%d",
		os.Getpid(), elapsed, *idlePoll, *idleBoards, *idleSubscribers, 100*float64(user+sys)/float64(elapsed), float64(user)/1e6, float64(sys)/1e6, y.Nvcsw-x.Nvcsw, y.Nivcsw-x.Nivcsw, b.Mallocs-a.Mallocs, b.TotalAlloc-a.TotalAlloc, float64(b.TotalAlloc-a.TotalAlloc)/elapsed.Seconds(), b.NumGC-a.NumGC, g, runtime.NumGoroutine(), a.HeapAlloc, b.HeapAlloc, f.reconciles.Load()-cycles, f.scans.Load()-scans, f.validations(t)-checks, f.starts.Load()-starts)
}
