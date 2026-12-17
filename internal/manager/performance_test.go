package manager

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

func TestOwnerPollingDuringReadTraffic(t *testing.T) {
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	var reads atomic.Int64
	progress := make(chan struct{}, 1)
	listKeyboards = func() ([]platform.KeyboardDevice, error) {
		if reads.Load() >= managerCommandQueueSize {
			select {
			case progress <- struct{}{}:
			default:
			}
		}
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
	}()
	workers.Go(func() { m.run(ctx, 10*time.Millisecond) })
	for range 8 {
		workers.Go(func() {
			for ctx.Err() == nil {
				result := m.submitCommand(ctx, func(context.Context, *manager) commandResult {
					reads.Add(1)
					return commandResult{followUp: noFollowUp}
				})
				if result.err != nil && ctx.Err() == nil {
					t.Errorf("read failed: %v", result.err)
					return
				}
			}
		})
	}
	select {
	case <-progress:
	case <-ctx.Done():
		t.Fatalf("polling stalled under load after %d reads", reads.Load())
	}
}

func BenchmarkBehaviorCheck(b *testing.B) {
	layout := strings.Repeat("\n(deflayer base a b c d e f g h)", 512)
	for _, tc := range []struct {
		name, suffix string
		want         bool
	}{
		{"layout", "", false},
		{"comment", "\n;; device-file", false},
		{"owned", "\n(defcfg)", true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			text := layout + tc.suffix
			for b.Loop() {
				if containsManagerOwnedConfiguration(text) != tc.want {
					b.Fatal(tc.name)
				}
			}
		})
	}
}

func managedBenchmarkManager(b *testing.B) *manager {
	m := &manager{managedConfigDir: b.TempDir(), managedConfigs: make(map[string]managedConfiguration), maxConfigBytes: defaultMaxConfigBytes}
	data := []byte(`input (device-file "/dev/null")`)
	for i := range 32 {
		id := fmt.Sprintf("cfg_%032x", i)
		config := managedConfiguration{ID: id, Enabled: true, ContentRevision: uint64(i + 1), Digest: configurationDigest(data)}
		m.managedConfigs[id] = config
		path := m.managedConfigurationPath(config)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			b.Fatal(err)
		}
	}
	return m
}

func TestLatestConfigurationOperations(t *testing.T) {
	m := &manager{managedConfigs: map[string]managedConfiguration{"a": {ID: "a"}, "b": {ID: "b"}}, operations: make(map[string]Operation)}
	for _, op := range []Operation{
		{ID: "z", Resource: ResourceRef{Kind: ResourceConfiguration, ID: "a"}, UpdatedAt: time.Unix(1, 0)},
		{ID: "a", Resource: ResourceRef{Kind: ResourceConfiguration, ID: "a"}, UpdatedAt: time.Unix(2, 0)},
		{ID: "b", Resource: ResourceRef{Kind: ResourceConfiguration, ID: "a"}, UpdatedAt: time.Unix(2, 0)},
		{ID: "other", Resource: ResourceRef{Kind: ResourceManager, ID: "b"}},
	} {
		m.operations[op.ID] = op
	}
	first := m.latestConfigurationOperations()
	delete(m.operations, "b")
	next := m.latestConfigurationOperations()
	if len(first) != 1 || first["a"] == nil || first["a"].ID != "b" || next["a"] == nil || next["a"].ID != "a" {
		t.Fatalf("unexpected latest operations: %v, %v", first, next)
	}
}

func BenchmarkManagedState(b *testing.B) {
	for _, count := range []int{0, 128} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			m := managedBenchmarkManager(b)
			m.operations = make(map[string]Operation)
			for i := range count {
				id := fmt.Sprint(i)
				m.operations[id] = Operation{ID: id, Resource: ResourceRef{Kind: ResourceConfiguration, ID: fmt.Sprintf("cfg_%032x", i%32)}}
			}
			for b.Loop() {
				m.refreshPublicState()
			}
		})
	}
}

func BenchmarkManagedInputs(b *testing.B) {
	m := managedBenchmarkManager(b)
	for b.Loop() {
		inputs, err := m.configurationInputs()
		if err != nil || len(inputs.paths) != len(m.managedConfigs) {
			b.Fatal(len(inputs.paths), err)
		}
	}
}

func BenchmarkConfigRead(b *testing.B) {
	for _, layers := range []int{1, 512} {
		b.Run(fmt.Sprint(layers), func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "board.kbd")
			data := []byte(`input (device-file "/dev/null")` + strings.Repeat("\n(deflayer base a b c d e f g h)", layers))
			if err := os.WriteFile(path, data, 0600); err != nil {
				b.Fatal(err)
			}
			want := configurationDigest(data)
			for b.Loop() {
				device, digest, err := readConfig(path)
				if err != nil || device != "/dev/null" || digest != want {
					b.Fatal(device, digest, err)
				}
			}
		})
	}
}

func BenchmarkDeviceWithOutput(b *testing.B) {
	data := []byte(`(defcfg input (device-file "/dev/null") output (uinput-sink "keyboard"))` +
		strings.Repeat("\n(deflayer base a b c d e f g h)", 512))
	for b.Loop() {
		if device, err := deviceFileFromData(data); err != nil || device != "/dev/null" {
			b.Fatal(device, err)
		}
	}
}

func BenchmarkDeviceExtraction(b *testing.B) {
	data := []byte(`input (device-file "/dev/null")` + strings.Repeat("\n(deflayer base a b c d e f g h)", 512))
	for b.Loop() {
		if device, err := deviceFileFromData(data); err != nil || device != "/dev/null" {
			b.Fatal(device, err)
		}
	}
}

func TestDeviceExtractionAllocationGrowth(t *testing.T) {
	allocations := func(layers int) float64 {
		data := []byte(`input (device-file "/dev/null")` + strings.Repeat("\n(deflayer base a b c)", layers))
		return testing.AllocsPerRun(10, func() {
			if device, err := deviceFileFromData(data); err != nil || device != "/dev/null" {
				t.Fatal(device, err)
			}
		})
	}
	if small, large := allocations(1), allocations(512); large > small+2 {
		t.Fatalf("allocations grew with unrelated layers: %.0f to %.0f", small, large)
	}
}

func FuzzDeviceExtraction(f *testing.F) {
	f.Add(`input input (device-file "first") input (device-file "second")`)
	f.Add(`input (device-file "") input (device-file "second")`)
	f.Add(`input (device-file "valid") "unterminated`)
	f.Add("input ; comment\n(device-file \"a\\tb\")")
	f.Fuzz(func(t *testing.T, text string) {
		data := []byte(text)
		tokens, err := tokenizeConfig(data)
		got, gotErr := deviceFileFromData(data)
		if fmt.Sprint(err) != fmt.Sprint(gotErr) {
			t.Fatalf("error %v, want %v", gotErr, err)
		}
		want := ""
		for i := 0; i+3 < len(tokens); i++ {
			if tokens[i] == (configToken{'s', "input"}) && tokens[i+1].kind == '(' &&
				tokens[i+2] == (configToken{'s', "device-file"}) && tokens[i+3].kind == 'q' {
				want = tokens[i+3].value
				break
			}
		}
		if got != want {
			t.Fatalf("device %q, want %q", got, want)
		}
	})
}

func BenchmarkReplayTail(b *testing.B) {
	m := &manager{}
	for range maxRetainedEvents + 3 {
		m.publishEvent(EventDeviceAdded, ResourceRef{}, "", nil)
	}
	after := m.nextEventID - 2
	for b.Loop() {
		sub := m.subscribeEvents(eventsSubscribeParams{AfterEventID: &after})
		m.unsubscribeEvents(sub.ID)
		if len(sub.Replay) != 2 {
			b.Fatal(len(sub.Replay))
		}
	}
}

func FuzzEventTail(f *testing.F) {
	f.Add(uint16(1024), uint16(1), uint16(2))
	f.Add(uint16(0), uint16(0), uint16(0))
	f.Fuzz(func(t *testing.T, size, start, count uint16) {
		n := int(size) % (maxRetainedEvents + 1)
		m := &manager{events: make([]Event, n), eventStart: int(start) % max(n, 1)}
		for i := range n {
			m.events[(i+m.eventStart)%n].EventID = uint64(i + 1)
		}
		k := int(count) % (n + 1)
		tail := m.eventTail(k)
		for i := range k {
			if tail[i].EventID != uint64(n-k+i+1) {
				t.Fatalf("incorrect replay at offset %d", i)
			}
		}
	})
}

func BenchmarkFanout(b *testing.B) {
	for _, n := range []int{0, 1, 16} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			m := &manager{}
			for range n {
				m.subscribeEvents(eventsSubscribeParams{})
			}
			for b.Loop() {
				m.publishEvent(EventDeviceAdded, ResourceRef{}, "", nil)
				for _, sub := range m.eventSubscribers {
					<-sub.events
				}
			}
		})
	}
}

func BenchmarkExternalID(b *testing.B) {
	for b.Loop() {
		opaqueExternalConfigurationID("/home/test/.config/kmonad/keyboard.kbd")
	}
}

func BenchmarkSignature(b *testing.B) {
	path := b.TempDir()
	for b.Loop() {
		if _, err := fileSignature(path); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMatchingRoles(b *testing.B) {
	m := &manager{managedConfigs: make(map[string]managedConfiguration)}
	var names []string
	for i := range 32 {
		id := fmt.Sprint(i)
		m.managedConfigs[id] = managedConfiguration{Model: ManagedConfigurationModel{DeviceID: id}}
		names = append(names, managedOutputName(id))
	}
	for b.Loop() {
		isOutput := m.outputNames()
		for _, name := range names {
			if !isOutput(name) {
				b.Fatal(name)
			}
		}
	}
}

func BenchmarkRetainedRoles(b *testing.B) {
	m := &manager{devices: make(map[string]Device), managedConfigs: make(map[string]managedConfiguration)}
	for i := range 32 {
		id := fmt.Sprint(i)
		m.devices[id] = Device{ID: id, DisplayName: "keyboard"}
		m.managedConfigs[id] = managedConfiguration{Model: ManagedConfigurationModel{DeviceID: id}}
	}
	for b.Loop() {
		m.reclassifyRetainedManagerOutputs(nil, m.outputNames())
	}
}

func BenchmarkOperations(b *testing.B) {
	m := &manager{operations: make(map[string]Operation)}
	for i := range 64 {
		id := fmt.Sprint(i)
		m.operations[id] = Operation{ID: id, UpdatedAt: time.Unix(int64(i%5), 0)}
	}
	for b.Loop() {
		m.operationList()
	}
}

func BenchmarkReconcile(b *testing.B) {
	benchmarkInventory(b, false)
}

func BenchmarkInventory(b *testing.B) {
	benchmarkInventory(b, true)
}

func benchmarkInventory(b *testing.B, inventoryOnly bool) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return nil, nil }
	for _, count := range []int{0, 32} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			m := &manager{configDir: b.TempDir(), maxConfigBytes: defaultMaxConfigBytes, maxConfigs: 64}
			for i := range count {
				path := filepath.Join(m.configDir, fmt.Sprintf("%d.kbd", i))
				if err := os.WriteFile(path, []byte(`input (device-file "/nonexistent/kbd")`), 0600); err != nil {
					b.Fatal(err)
				}
			}
			m.reconcile(time.Now())
			for b.Loop() {
				if inventoryOnly {
					m.refreshInventory()
					continue
				}
				m.reconcile(time.Now())
			}
		})
	}
}

func TestReusedPublicStateDoesNotResurrectRemovedDevices(t *testing.T) {
	m := &manager{devices: map[string]Device{"first": {ID: "first"}}}
	m.refreshPublicState()
	delete(m.devices, "first")
	m.refreshPublicState()
	cursor := m.nextEventID
	for range 3 {
		state := m.refreshPublicState()
		if len(state.devices) != 0 || m.nextEventID != cursor {
			t.Fatal("removed device or its diagnostics reappeared")
		}
	}
}
