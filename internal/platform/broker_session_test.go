//go:build linux || darwin

package platform

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPortableBrokerAcknowledgement(t *testing.T) {
	for _, prefix := range []string{"", "denied\n", "not started\n"} {
		ack := &brokerAcknowledgement{}
		_, _ = ack.Write([]byte(prefix + "start"))
		if ack.ready.Load() {
			t.Fatal("partial or invalid start confirmed")
		}
		_, _ = ack.Write([]byte("ed\n"))
		if ack.ready.Load() != (prefix == "") {
			t.Fatalf("unexpected activation after prefix %q", prefix)
		}
	}
}

func TestPortableApprovedLease(t *testing.T) {
	root := t.TempDir()
	store, err := NewBrokerSnapshotStore(filepath.Join(root, "approved"), 1024, nil)
	if err != nil {
		t.Fatal(err)
	}
	command := filepath.Join(root, "child")
	if err := os.WriteFile(command, []byte("#!/bin/sh\nif [ \"$1\" = --dry-run ]; then exit 0; fi\nexec sleep 15\n"), 0700); err != nil {
		t.Fatal(err)
	}
	b := launchBroker{store: store, auth: NewBrokerAuthorizer(nil), command: command}
	digest, err := approvedDigest(strings.NewReader("approved"), 1024)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.Stage(SnapshotGrant{"501", "session", digest, time.Now().Add(time.Minute)}, strings.NewReader("approved"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(uid string, accepted bool) error {
		t.Helper()
		client, server := net.Pipe()
		defer client.Close()
		_ = client.SetDeadline(time.Now().Add(3 * time.Second))
		result := make(chan error, 1)
		go func() { result <- b.serve(context.Background(), server, uid) }()
		if err := json.NewEncoder(client).Encode(BrokerWireRequest{1, BrokerStart, "request", "session", digest}); err != nil {
			t.Fatal(err)
		}
		line, _ := bufio.NewReader(client).ReadString('\n')
		client.Close()
		if (line == "started\n") != accepted {
			t.Fatalf("unexpected lease for %s: %q", uid, line)
		}
		select {
		case err := <-result:
			return err
		case <-time.After(3 * time.Second):
			t.Fatal("child outlived lease")
			return nil
		}
	}
	if err := run("502", false); !errors.Is(err, ErrBrokerSnapshotMissing) {
		t.Fatal(err)
	}
	b.confirm = func(context.Context, int, string, string) error { return ErrProcessGone }
	if err := run("501", false); !errors.Is(err, ErrProcessGone) {
		t.Fatalf("failed exec acknowledged: %v", err)
	}
	b.confirm = func(context.Context, int, string, string) error { return nil }
	run("501", true)
	run("501", true)
	if err := os.Remove(snapshot.path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(snapshot.path, []byte("changed"), 0400); err != nil {
		t.Fatal(err)
	}
	if err := run("501", false); !errors.Is(err, ErrBrokerUnauthorized) {
		t.Fatal(err)
	}
}
