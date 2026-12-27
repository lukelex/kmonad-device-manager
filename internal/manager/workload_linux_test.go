package manager

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/lukelex/kmonad-device-manager/tests/idle"
)

var workloads = flag.Bool("idle.workloads", false, "run instrumented event and recovery scenarios separately from idle timing")

func startIdleOwner(t *testing.T, f *idleFixture, poll time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); f.run(ctx, poll) }()
	t.Cleanup(func() { cancel(); <-done })
	barrier(t, ctx, f.manager)
	return ctx
}

func barrier(t *testing.T, ctx context.Context, m *manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if result := m.submitCommand(ctx, func(context.Context, *manager) commandResult { return commandResult{followUp: noFollowUp} }); result.err != nil {
		t.Fatal(result.err)
	}
}

// Count fsnotify deliveries in diagnostic runs only. Forward through another
// bounded queue; this can change batching, so don't use it for CPU baselines.
func countEvents(t *testing.T) *atomic.Uint64 {
	original := newWatcher
	var count atomic.Uint64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	t.Cleanup(func() { newWatcher = original; close(stop); wg.Wait() })
	newWatcher = func() (*fsnotify.Watcher, error) {
		w, err := original()
		if err != nil {
			return nil, err
		}
		in := w.Events
		out := make(chan fsnotify.Event, cap(in))
		w.Events = out
		wg.Go(func() {
			defer close(out)
			for e := range in {
				count.Add(1)
				select {
				case out <- e:
				case <-stop:
					return
				}
			}
		})
		return w, nil
	}
	return &count
}

func TestIdleWorkloads(t *testing.T) {
	if !*workloads {
		t.Skip("use -idle.workloads")
	}
	for _, scenario := range []string{"hotplug", "replace", "burst", "unrelated", "activity", "exit", "clients"} {
		t.Run(scenario, func(t *testing.T) {
			f := newIdleFixture(t, 1, false)
			events := countEvents(t)
			poll := time.Hour
			if scenario == "exit" {
				poll = *idlePoll
			}
			ctx := startIdleOwner(t, f, poll)
			node := filepath.Join(f.nodes, "event0")
			cfg := filepath.Join(f.configDir, "0.kbd")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(cfg)
			must(err)
			status := readStatusFile(f.statusPath)
			if status == nil || status.Configurations[0].ProcessID == 0 {
				t.Fatal("missing fixture child")
			}
			child, err := os.FindProcess(status.Configurations[0].ProcessID)
			must(err)
			defer child.Release()
			cycles, scans, checks := f.reconciles.Load(), f.scans.Load(), f.validations(t)
			var delays []time.Duration
			start := time.Now()
			before := idle.Usage()
			until := func(since time.Time, counter *atomic.Uint64, target uint64) {
				t.Helper()
				for counter.Load() < target {
					if time.Since(since) > 2*poll+6*time.Second || time.Since(since) > time.Minute {
						t.Fatal("no recovery")
					}
					time.Sleep(200 * time.Microsecond)
				}
				barrier(t, ctx, f.manager)
				delays = append(delays, time.Since(since))
			}
			switch scenario {
			case "hotplug":
				for i := range 20 {
					now := time.Now()
					must(os.Remove(node))
					until(now, &f.stops, uint64(i+1))
					now = time.Now()
					must(os.Symlink("/dev/null", node))
					until(now, &f.starts, uint64(i+2))
				}
			case "replace":
				for i := range 20 {
					tmp := filepath.Join(f.configDir, "edit.tmp")
					must(os.WriteFile(tmp, append(data, fmt.Sprintf("\n;; %d", i)...), 0600))
					now := time.Now()
					must(os.Rename(tmp, cfg))
					until(now, &f.starts, uint64(i+2))
				}
			case "burst", "unrelated":
				for i := range 100 {
					if scenario == "burst" {
						must(os.Chmod(cfg, 0600))
					} else {
						must(os.WriteFile(filepath.Join(f.configDir, fmt.Sprintf("other%d", i)), nil, 0600))
					}
				}
			case "activity":
				stream, err := os.OpenFile(f.fifo, os.O_RDWR, 0)
				must(err)
				defer stream.Close()
				ticker := time.NewTicker(10 * time.Millisecond)
				defer ticker.Stop()
				for range 500 {
					<-ticker.C
					_, err := stream.WriteString("x\n")
					must(err)
				}
			case "exit":
				must(child.Kill())
				until(start, &f.starts, 2)
			case "clients":
				path := filepath.Join(filepath.Dir(f.statusPath), "api.sock")
				server, err := startAPIServer(path, "fixture", f.manager)
				must(err)
				serverCtx, stop := context.WithCancel(ctx)
				go server.run(serverCtx)
				defer func() { stop(); <-server.finished }()
				for range 4 {
					reader, conn := dialAPI(t, path)
					writeAPIRequest(t, conn, `{"type":"request","id":"hello","method":"session.hello","params":{"supported_versions":[1]}}`)
					if r := readAPIResponse(t, reader); r.Error != nil {
						t.Fatal(r.Error)
					}
					writeAPIRequest(t, conn, `{"type":"request","id":"sub","method":"events.subscribe","params":{}}`)
					if r := readAPIResponse(t, reader); r.Error != nil {
						t.Fatal(r.Error)
					}
					for i := range 10 {
						writeAPIRequest(t, conn, fmt.Sprintf(`{"type":"request","id":"s%d","method":"snapshot.get","params":{}}`, i))
						if r := readAPIResponse(t, reader); r.Error != nil {
							t.Fatal(r.Error)
						}
					}
				}
			}
			time.Sleep(100 * time.Millisecond)
			barrier(t, ctx, f.manager)
			after := idle.Usage()
			slices.Sort(delays)
			if len(delays) > 0 {
				t.Logf("n=%d p50=%v p95=%v max=%v", len(delays), delays[(len(delays)-1)/2], delays[(len(delays)*95-1)/100], delays[len(delays)-1])
			}
			t.Logf("wall=%v cpu_ms=%.3f events=%d cycles=%d scans=%d checks=%d launches=%d", time.Since(start), float64(after.Utime.Nano()+after.Stime.Nano()-before.Utime.Nano()-before.Stime.Nano())/1e6, events.Load(), f.reconciles.Load()-cycles, f.scans.Load()-scans, f.validations(t)-checks, f.starts.Load()-1)
		})
	}
}

func BenchmarkIdleClient(b *testing.B) {
	for b.Loop() {
		server, client := net.Pipe()
		go serveAPIClient(b.Context(), server, "fixture", "fixture", &manager{})
		_, err := fmt.Fprintln(client, `{"type":"request","id":"hello","method":"session.hello","params":{"supported_versions":[1]}}`)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := bufio.NewReader(client).ReadBytes('\n'); err != nil {
			b.Fatal(err)
		}
		client.Close()
	}
}

func BenchmarkIdleMetrics(b *testing.B) {
	f := newIdleFixture(b, 1, false)
	f.reconcile(time.Now())
	handler := metricsHandler(f.manager)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			handler(httptest.NewRecorder(), nil)
		}
	})
	if f.reconciles.Load() != 1 || f.scans.Load() != 1 {
		b.Fatal("scraping metrics triggered discovery or reconciliation")
	}
}
