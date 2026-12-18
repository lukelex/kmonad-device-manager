package platform

import (
	"io"
	"testing"
	"time"
)

func TestPortableLocalPipe(t *testing.T) {
	system := Default()
	path, err := system.APISocketPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := system.DialAPISocket(`\\remote\pipe\other`); err == nil {
		t.Fatal("accepted a remote endpoint")
	}
	listener, err := system.ListenAPISocket(path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if other, err := system.ListenAPISocket(path); err == nil {
		other.Close()
		t.Fatal("a second server acquired the same pipe")
	}
	done := make(chan error, 1)
	go func() {
		peer, err := listener.Accept()
		if err == nil {
			defer peer.Close()
			var data [1]byte
			_, err = io.ReadFull(peer, data[:])
			if err == nil && data[0] != 42 {
				err = io.ErrUnexpectedEOF
			}
		}
		done <- err
	}()
	conn, err := system.DialAPISocket(path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte{42}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("local pipe did not deliver the request")
	}
}
