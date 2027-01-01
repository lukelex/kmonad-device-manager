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
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

type engineHost interface {
	StartControlled(string, string, string, *os.File, io.Writer, io.Writer) (platform.ChildProcess, error)
	ReportContext(context.Context, []string, func(string)) error
}

type preferences struct {
	engineSettings
	HistoryDir string   `json:"history_dir"`
	Reporter   []string `json:"reporter"`
	override   bool
}

type controller struct {
	engineHost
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

func (m *manager) startWithPreferences(command, config, launch string, stdout, stderr io.Writer) (platform.ChildProcess, *controller, error) {
	backend, supported := host.(engineHost)
	if !supported {
		child, err := host.StartKMonad(command, []string{launch}, stdout, stderr)
		return child, nil, err
	}
	id := m.engineID(config)
	pref := environmentPreferences(config, id)
	if saved, err := m.readSettings(id); err != nil {
		logConfigEvent("invalid_engine_settings", config, "cannot load saved engine preferences; using service defaults", nil)
	} else if saved != nil {
		pref.engineSettings = *saved
		pref.override = true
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
	_, source := host.Engine()
	if source != "bundled" && !pref.Persist && !pref.Control && !pref.Statistics && len(pref.Reporter) == 0 {
		child, err := host.StartKMonad(command, []string{launch}, stdout, stderr)
		return child, nil, err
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
	c := &controller{backend, pref, config, input, output, make(chan engineCall)}
	child, err := backend.StartControlled(command, launch, stateFile, reader, writer, stderr)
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

func (c *controller) report(ctx context.Context, commands chan<- string) {
	send := func(line string) {
		select {
		case commands <- line:
		case <-ctx.Done():
		}
	}
	err := c.ReportContext(ctx, c.Reporter, func(line string) {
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
	})
	send("mouse")
	send("context")
	if ctx.Err() == nil && err != nil {
		logConfigEvent("context_stopped", c.config, "context reporter stopped", map[string]any{"error": err.Error()})
	}
}

func (c *controller) run(process *processState, stopping <-chan struct{}) {
	defer c.close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-stopping:
			c.close()
		case <-ctx.Done():
		}
	}()
	lines := bufio.NewScanner(c.output)
	request := func(line string) (engineReply, bool) {
		var reply engineReply
		if _, err := fmt.Fprintln(c.input, line); err != nil || !lines.Scan() {
			return reply, false
		}
		return reply, json.Unmarshal(lines.Bytes(), &reply) == nil
	}
	commands := make(chan string)
	if len(c.Reporter) > 0 {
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
			stats = newMeter(path)
			defer stats.save()
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			ticks = ticker.C
		} else {
			logConfigEvent("statistics_unavailable", c.config, "KMonad rejected stats on", nil)
		}
	}
	for {
		select {
		case <-stopping:
			return
		case call := <-c.calls:
			reply, ok := request(call.line)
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
			if !ok || !reply.OK {
				return
			}
			layer := reply.Status.Base
			if len(reply.Status.Layers) > 0 {
				layer = reply.Status.Layers[0]
			}
			process.typing.Store(stats.sample(time.Now(), layer, reply.Presses))
		}
	}
}
