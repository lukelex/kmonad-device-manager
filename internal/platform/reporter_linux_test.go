package platform

import (
	"context"
	"encoding/binary"
	"net"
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
	go func() { done <- watchFocus(ctx, func(line string) { lines <- line }) }()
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
	for i, tree := range []string{`{"nodes":[{"focused":true,"app_id":"browser"}]}`, `{"floating_nodes":[{"focused":true,"window_properties":{"class":"term"}}]}`} {
		if k, _, err := ipcRead(conn); err != nil || k != 4 {
			t.Fatal(k, err)
		}
		ipcSend(conn, 4, tree)
		select {
		case got := <-lines:
			if got != []string{"focus browser", "focus term"}[i] {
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
