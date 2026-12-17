package manager

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

func BenchmarkDeviceExtraction(b *testing.B) {
	data := []byte(`input (device-file "/dev/null")` + strings.Repeat("\n(deflayer base a b c d e f g h)", 512))
	for b.Loop() {
		if device, err := deviceFileFromData(data); err != nil || device != "/dev/null" {
			b.Fatal(device, err)
		}
	}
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

func BenchmarkReconcile(b *testing.B) {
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
				m.reconcile(time.Now())
			}
		})
	}
}
