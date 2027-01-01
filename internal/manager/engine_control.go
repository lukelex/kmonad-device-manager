package manager

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

func (p preferences) requested() bool { return p.Control || p.Statistics || p.Persist || p.reporting() }

func (p preferences) reporting() bool {
	return len(p.Reporter) > 0 || len(p.Apps) > 0 || p.MouseLayer != ""
}

type preferences struct {
	engineSettings
	HistoryDir string   `json:"history_dir"`
	Reporter   []string `json:"reporter"`
	override   bool
}

type persistenceLog struct {
	dest   io.Writer
	failed atomic.Bool
	tail   string
}

// KMonad reports asynchronous write failures only on stderr. Retain a
// bounded suffix for split writes; never publish raw engine output.
func (w *persistenceLog) Write(data []byte) (int, error) {
	text := w.tail + string(data)
	if strings.Contains(text, "Cannot save keyboard settings") || strings.Contains(text, "Invalid KMonad state file") || strings.Contains(text, ".state:") {
		w.failed.Store(true)
	}
	w.tail = text[max(0, len(text)-32):]
	return w.dest.Write(data)
}

type controller struct {
	layers          []string
	statsActive     atomic.Bool
	statsFailed     atomic.Bool
	focusReady      atomic.Bool
	mouseReady      atomic.Bool
	reporterStopped atomic.Bool
	persistence     *persistenceLog
	updates         chan<- struct{}
	latest          atomic.Pointer[runtimeStatus]
	failed          atomic.Bool
	backend         platform.System
	preferences
	config        string
	input, output *os.File
	calls         chan engineCall
}

func (m *manager) engineID(config string) string {
	for id, cfg := range m.managedConfigs {
		if m.managedConfigurationPath(cfg) == config {
			return id
		}
	}
	return opaqueExternalConfigurationID(config)
}

func (m *manager) engineStateDir() string {
	if m.managedConfigDir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(m.managedConfigDir), "engine")
}

func environmentPreferences(config, id string) preferences {
	var settings map[string]preferences
	if raw := os.Getenv("KDM_ENGINE_SETTINGS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &settings); err != nil {
			logConfigEvent("invalid_engine_settings", config, "ignoring invalid KDM_ENGINE_SETTINGS", nil)
			settings = nil
		}
	}

	pref, found := settings[id]
	if !found {
		pref = settings[config]
	}
	return pref
}

func (m *manager) supportsControl() bool {
	return m.kmonad.Features != nil && m.kmonad.Features.Control
}

func (m *manager) preferencesFor(config, id string) preferences {
	pref := environmentPreferences(config, id)
	if saved, err := m.readSettings(id); err != nil {
		logConfigEvent("invalid_engine_settings", config, "cannot load saved engine preferences; using service defaults", nil)
	} else if saved != nil {
		pref.engineSettings = *saved
		pref.override = true
	}
	if host.Features().SharedSupervision {
		pref.Reporter = nil
		pref.Apps = nil
		pref.MouseLayer = ""
	}
	return pref
}

func (m *manager) startWithPreferences(command, config, launch string, stdout, stderr io.Writer) (platform.ChildProcess, *controller, error) {
	id := m.engineID(config)
	pref := m.preferencesFor(config, id)
	_, source := host.Engine()
	requested := source == "bundled" || pref.requested()
	if !requested || !m.supportsControl() || pref.Persist && !m.kmonad.Features.StateFile {
		if requested {
			logConfigEvent("control_unavailable", config, "requested runtime features unavailable; using standard supervision", nil)
		}
		child, err := host.StartKMonad(command, []string{launch}, stdout, stderr)
		return child, nil, err
	}
	var stateFile string
	if pref.Persist {
		dir := m.engineStateDir()
		if dir == "" {
			return nil, nil, fmt.Errorf("engine state directory unavailable")
		}
		if err := host.PrepareStateDirectory(dir); err != nil {
			return nil, nil, err
		}
		stateFile = filepath.Join(dir, id+".state")
	}
	reader, input, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	defer reader.Close()
	output, writer, err := os.Pipe()
	if err != nil {
		input.Close()
		return nil, nil, err
	}
	defer writer.Close()
	historyKey := config
	if _, ok := m.managedConfigs[id]; ok {
		historyKey = id
	}
	c := &controller{backend: host, preferences: pref, config: historyKey, input: input, output: output, calls: make(chan engineCall)}
	c.updates = m.runtimeUpdates
	args := []string{"--control"}
	if m.kmonad.Features != nil && m.kmonad.Features.StatusJSON {
		args = append([]string{"--status-json"}, args...)
	}
	if stateFile != "" {
		args = append(args, "--state-file", stateFile)
		c.persistence = &persistenceLog{dest: stderr}
		stderr = c.persistence
	}
	child, err := host.StartControlled(command, append(args, launch), reader, writer, stderr)
	if err != nil {
		c.close()
		return nil, nil, err
	}
	return child, c, nil
}

func (c *controller) close() {
	c.input.Close()
	c.output.Close()
}

type engineReply struct {
	OK      bool           `json:"ok"`
	Presses map[string]int `json:"presses"`
	Status  runtimeStatus  `json:"status"`
}

func (c *controller) sourcesReady() bool {
	return len(c.Reporter) > 0 || (len(c.Apps) == 0 || c.focusReady.Load()) && (c.MouseLayer == "" || c.mouseReady.Load())
}

// Retry the failing source independently; a missing mouse must not clear focus.
func (c *controller) retrySource(ctx context.Context, ready *atomic.Bool, clear string, run func(func(string)) error, send func(string)) {
	for ctx.Err() == nil {
		err := run(func(line string) { ready.Store(true); send(line) })
		ready.Store(false)
		if ctx.Err() != nil {
			return
		}
		send(clear)
		logConfigEvent("reporter_retry", c.config, "automatic layer source disconnected", map[string]any{"source": clear, "error": fmt.Sprint(err)})
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (c *controller) report(ctx context.Context, commands chan<- string) {
	send := func(line string) {
		select {
		case commands <- line:
		case <-ctx.Done():
		}
	}
	handle := func(line string) {
		verb, arg, _ := strings.Cut(line, " ")
		switch verb {
		case "focus":
			layer := c.Apps[arg]
			if !strings.ContainsAny(layer, "\r\n") {
				send("context " + layer)
			}
		case "mouse":
			if c.override && arg != "" {
				line = "mouse " + c.MouseLayer
			}
			send(line)
		}
	}
	if len(c.Reporter) == 0 {
		if len(c.Apps) > 0 {
			go c.retrySource(ctx, &c.focusReady, "focus", func(cb func(string)) error { return c.backend.ReportFocus(ctx, c.Titles, cb) }, handle)
		}
		if c.MouseLayer != "" {
			go c.retrySource(ctx, &c.mouseReady, "mouse", func(cb func(string)) error {
				return c.backend.ReportMouse(ctx, c.MouseLayer, time.Duration(c.MouseTimeout)*time.Millisecond, cb)
			}, handle)
		}
		return
	}
	err := c.backend.ReportContext(ctx, c.Reporter, handle)
	if ctx.Err() == nil {
		c.reporterStopped.Store(true)
	}
	send("mouse")
	send("context")
	if ctx.Err() == nil && err != nil {
		logConfigEvent("context_stopped", c.config, "context reporter stopped", map[string]any{"error": err.Error()})
	}
}

func (c *controller) run(process *processState, stopping <-chan struct{}) {
	defer c.close()
	defer c.failed.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-stopping:
			c.close()
		case <-ctx.Done():
		}
	}()
	replies := make(chan engineReply)
	go func() {
		defer close(replies)
		lines := bufio.NewScanner(c.output)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			var frame struct {
				OK *bool `json:"ok"`
				runtimeStatus
			}
			if json.Unmarshal(lines.Bytes(), &frame) != nil {
				return
			}
			if frame.OK == nil {
				if frame.Base == "" {
					return
				}
				c.updateStatus(frame.runtimeStatus)
				continue
			}
			var r engineReply
			if json.Unmarshal(lines.Bytes(), &r) != nil {
				return
			}
			if r.OK && r.Status.Base != "" {
				c.updateStatus(r.Status)
			}
			select {
			case replies <- r:
			case <-ctx.Done():
				return
			}
		}
	}()
	request := func(line string) (engineReply, bool) {
		timer := time.AfterFunc(3*time.Second, c.close)
		defer timer.Stop()
		if _, err := fmt.Fprintln(c.input, line); err != nil {
			return engineReply{}, false
		}
		reply, ok := <-replies
		return reply, ok
	}
	commands := make(chan string)
	if c.reporting() {
		go c.report(ctx, commands)
	}
	var ticks <-chan time.Time
	var stats *meter
	if c.Statistics {
		reply, ok := request("stats on")
		if !ok {
			return
		}
		if reply.OK {
			path := ""
			if filepath.IsAbs(c.HistoryDir) {
				path = filepath.Join(c.HistoryDir, fmt.Sprintf("typing-%x.json", sha256.Sum256([]byte(c.config))))
			}
			c.statsActive.Store(true)
			stats = newMeter(path)
			defer stats.save()
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			ticks = ticker.C
		} else {
			c.statsFailed.Store(true)
			logConfigEvent("statistics_unavailable", c.config, "KMonad rejected stats on", nil)
		}
	}
	for {
		select {
		case <-stopping:
			return
		case <-replies: // EOF or unsolicited reply: stream is no longer synchronized.
			return
		case call := <-c.calls:
			reply, ok := c.runtimeRequest(call.line, request)
			if !ok {
				call.response <- engineReply{}
				return
			}
			call.response <- reply
		case line := <-commands:
			reply, ok := request(line)
			if !ok {
				return
			}
			if !reply.OK {
				verb, _, _ := strings.Cut(line, " ")
				if _, ok := request(verb); !ok {
					return
				}
			}
		case <-ticks:
			reply, ok := request("stats")
			if !ok {
				return
			}
			if !reply.OK {
				ticks = nil
				c.statsActive.Store(false)
				c.statsFailed.Store(true)
				continue
			}
			layer := reply.Status.Base
			if len(reply.Status.Layers) > 0 {
				layer = reply.Status.Layers[0]
			}
			process.typing.Store(stats.sample(time.Now(), layer, reply.Presses))
		}
	}
}
