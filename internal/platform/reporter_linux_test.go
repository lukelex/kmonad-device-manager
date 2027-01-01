package platform

import (
	"context"
	"encoding/binary"
	"net"
	"os"

	"golang.org/x/sys/unix"
	"path/filepath"
	"testing"
	"time"
)

func TestBuiltinReporter(t *testing.T) {
	addr := filepath.Join(t.TempDir(), "ipc")
	l, err := net.Listen("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv("SWAYSOCK", addr)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	lines := make(chan string, 2)
	done := make(chan error, 1)
	go func() {
		done <- (defaultSystem{}).ReportFocus(ctx, []TitleRule{{App: "browser", Pattern: "*Doc*", Alias: "docs"}}, func(line string) { lines <- line })
	}()
	conn, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	if k, _, err := ipcRead(conn); err != nil || k != 2 {
		t.Fatal(k, err)
	}
	ipcSend(conn, 2, `{"success":true}`)
	for i, tree := range []string{`{"nodes":[{"focused":true,"app_id":"browser","name":"Private Doc"}]}`, `{"floating_nodes":[{"focused":true,"window_properties":{"class":"term"}}]}`} {
		if k, _, err := ipcRead(conn); err != nil || k != 4 {
			t.Fatal(k, err)
		}
		ipcSend(conn, 4, tree)
		select {
		case got := <-lines:
			if got != []string{"focus docs", "focus term"}[i] {
				t.Fatal(got)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		ipcSend(conn, 1<<31, `{}`)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reporter did not stop")
	}
	b := make([]byte, 24)
	binary.NativeEndian.PutUint16(b[16:], 2)
	if relativeMotion(b, 16) {
		t.Fatal("zero motion")
	}
	b[20] = 1
	if !relativeMotion(b, 16) {
		t.Fatal("missed movement")
	}
}

func TestMotionReassertsOverlayAndUsesIdleTimeout(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "motions")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(fifo, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	t.Setenv("KDM_MOUSE_DEVICE", fifo)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	lines := make(chan string, 8)
	go func() {
		_ = (defaultSystem{}).ReportMouse(ctx, "nav", 300*time.Millisecond, func(s string) { lines <- s })
	}()
	want := func(s string) {
		t.Helper()
		select {
		case line := <-lines:
			if line != s {
				t.Fatalf("got %q want %q", line, s)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	want("mouse")
	event := make([]byte, binary.Size(unix.Timeval{})+8)
	binary.NativeEndian.PutUint16(event[len(event)-8:], unix.EV_REL)
	event[len(event)-4] = 1
	for i := 0; i < 2; i++ {
		if i > 0 {
			time.Sleep(65 * time.Millisecond)
		}
		if _, err := writer.Write(event); err != nil {
			t.Fatal(err)
		}
		want("mouse nav")
	}
	want("mouse")
}
