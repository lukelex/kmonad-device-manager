package manager

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
)

// Published summaries are immutable. Only the controller owns the rolling window.
type TypingSummary struct {
	WPM          int            `json:"wpm"`
	Best         int            `json:"best_wpm"`
	Daily        map[string]int `json:"daily_presses"`
	LayerSeconds map[string]int `json:"layer_seconds"`
}

type bucket struct {
	at    time.Time
	chars int
}

type meter struct {
	TypingSummary
	window   []bucket
	path     string
	dirty    bool
	lastSave time.Time
}

func newMeter(path string) *meter {
	m := &meter{path: path}
	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(data, &m.TypingSummary)
		}
		if err != nil && !os.IsNotExist(err) {
			m.path = "" // Preserve unreadable history.
			m.TypingSummary = TypingSummary{}
			logConfigEvent("typing_history_failed", path, "using session statistics", map[string]any{"error": err.Error()})
		}
	}
	m.WPM = 0
	if m.Daily == nil {
		m.Daily = make(map[string]int)
	}
	if m.LayerSeconds == nil {
		m.LayerSeconds = make(map[string]int)
	}
	return m
}

func (m *meter) save() {
	if m.path == "" || !m.dirty {
		return
	}
	data, err := json.Marshal(m.TypingSummary)
	if err == nil {
		err = writeAtomicFile(m.path, data, 0600)
	}
	if err != nil {
		logConfigEvent("typing_history_failed", m.path, "cannot save statistics", map[string]any{"error": err.Error()})
		return
	}
	m.dirty = false
}

func printable(key string) bool {
	switch key {
	case "KeySpace", "KeyMinus", "KeyEqual", "KeyLeftBrace", "KeyRightBrace", "KeySemicolon", "KeyApostrophe", "KeyGrave", "KeyBackslash", "KeyComma", "KeyDot", "KeySlash":
		return true
	}
	return len(key) == 4 && strings.HasPrefix(key, "Key") && strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", rune(key[3]))
}

func (m *meter) sample(now time.Time, layer string, presses map[string]int) *TypingSummary {
	chars, total := 0, 0
	for key, n := range presses {
		total += n
		if printable(key) {
			chars += n
		}
	}
	if total > 0 {
		m.Daily[now.Format(time.DateOnly)] += total
		if len(m.Daily) > 30 {
			days := slices.Sorted(maps.Keys(m.Daily))
			for _, day := range days[:len(days)-30] {
				delete(m.Daily, day)
			}
		}
		m.LayerSeconds[layer]++
		m.dirty = true
	}
	if chars > 0 {
		m.window = append(m.window, bucket{now, chars})
	}
	for len(m.window) > 0 && now.Sub(m.window[0].at) >= time.Minute {
		m.window = m.window[1:]
	}
	sum := 0
	for _, b := range m.window {
		sum += b.chars
	}
	m.WPM = sum / 5
	m.Best = max(m.Best, m.WPM)
	if m.dirty && now.Sub(m.lastSave) >= time.Minute {
		m.lastSave = now
		m.save()
	}
	return &TypingSummary{m.WPM, m.Best, maps.Clone(m.Daily), maps.Clone(m.LayerSeconds)}
}

func (s TypingSummary) dashboard() string {
	n := min(20, s.WPM/5)
	var b strings.Builder
	fmt.Fprintf(&b, "[%s%s] %d WPM · best %d\n  Active seconds:", strings.Repeat("=", n), strings.Repeat(" ", 20-n), s.WPM, s.Best)
	for _, layer := range slices.Sorted(maps.Keys(s.LayerSeconds)) {
		fmt.Fprintf(&b, " %q %d", layer, s.LayerSeconds[layer])
	}
	b.WriteString("\n  Presses:")
	days := slices.Sorted(maps.Keys(s.Daily))
	for _, day := range days[max(0, len(days)-7):] {
		fmt.Fprintf(&b, " %s %d", day, s.Daily[day])
	}
	return b.String()
}
