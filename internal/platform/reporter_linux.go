package platform

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func focusSocket() string {
	if path := os.Getenv("SWAYSOCK"); path != "" {
		return path
	}
	return os.Getenv("I3SOCK")
}
func (defaultSystem) ReporterSources() (bool, bool) {
	return focusSocket() != "", os.Getenv("KDM_MOUSE_DEVICE") != ""
}

// Read only the app identifier. Window titles and input data never leave the backend.
type focusNode struct {
	Focused bool   `json:"focused"`
	App     string `json:"app_id"`
	Props   struct {
		Class string `json:"class"`
	} `json:"window_properties"`
	Nodes    []focusNode `json:"nodes"`
	Floating []focusNode `json:"floating_nodes"`
}

func (n focusNode) active() (string, bool) {
	if n.Focused {
		if n.App != "" {
			return n.App, true
		}
		return n.Props.Class, true
	}
	for _, children := range [][]focusNode{n.Nodes, n.Floating} {
		for _, c := range children {
			if id, ok := c.active(); ok {
				return id, true
			}
		}
	}
	return "", false
}
func ipcSend(w io.Writer, kind uint32, payload string) error {
	b := make([]byte, 14+len(payload))
	copy(b, "i3-ipc")
	binary.NativeEndian.PutUint32(b[6:], uint32(len(payload)))
	binary.NativeEndian.PutUint32(b[10:], kind)
	copy(b[14:], payload)
	_, err := w.Write(b)
	return err
}
func ipcRead(r io.Reader) (uint32, []byte, error) {
	var h [14]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	size := binary.NativeEndian.Uint32(h[6:])
	if string(h[:6]) != "i3-ipc" || size > 8<<20 {
		return 0, nil, errors.New("invalid compositor response")
	}
	b := make([]byte, size)
	_, err := io.ReadFull(r, b)
	return binary.NativeEndian.Uint32(h[10:]), b, err
}
func watchFocus(ctx context.Context, send func(string)) error {
	conn, err := new(net.Dialer).DialContext(ctx, "unix", focusSocket())
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := ipcSend(conn, 2, `["window","workspace"]`); err != nil {
		return err
	}
	kind, data, err := ipcRead(conn)
	var ack struct {
		Success bool `json:"success"`
	}
	if err != nil || kind != 2 || json.Unmarshal(data, &ack) != nil || !ack.Success {
		return errors.New("focus subscription failed")
	}
	last := ""
	pending := false
	for {
		if !pending {
			if err := ipcSend(conn, 4, ""); err != nil {
				return err
			}
			pending = true
		}
		kind, data, err := ipcRead(conn)
		if err != nil {
			return err
		}
		if kind != 4 {
			continue
		}
		var tree focusNode
		if err := json.Unmarshal(data, &tree); err != nil {
			return err
		}
		id, _ := tree.active()
		if id != last {
			send("focus " + id)
			last = id
		}
		// Wait for the next window or workspace event before requesting another tree.
		if _, _, err := ipcRead(conn); err != nil {
			return err
		}
		pending = false
	}
}
func relativeMotion(b []byte, offset int) bool {
	for len(b) >= offset+8 {
		ev := b[offset:]
		if binary.NativeEndian.Uint16(ev) == unix.EV_REL && binary.NativeEndian.Uint16(ev[2:]) <= 1 && binary.NativeEndian.Uint32(ev[4:]) != 0 {
			return true
		}
		b = b[offset+8:]
	}
	return false
}
func (defaultSystem) ReportLayers(parent context.Context, focus bool, mouse string, send func(string)) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	failures := make(chan error, 2)
	motion := make(chan struct{}, 1)
	if focus {
		go func() { failures <- watchFocus(ctx, send) }()
	}
	if mouse != "" {
		f, err := os.OpenFile(os.Getenv("KDM_MOUSE_DEVICE"), os.O_RDONLY|unix.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		observer := &linuxKeypressObserver{file: f}
		go func() {
			failures <- observer.wait(ctx, func(data []byte, offset int) bool {
				if relativeMotion(data, offset) {
					select {
					case motion <- struct{}{}:
					default:
					}
				}
				return false
			})
		}()
	}
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	active := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-failures:
			return err
		case <-motion:
			if !active {
				send("mouse " + mouse)
				active = true
			}
			timer.Reset(800 * time.Millisecond)
		case <-timer.C:
			send("mouse")
			active = false
		}
	}
}
