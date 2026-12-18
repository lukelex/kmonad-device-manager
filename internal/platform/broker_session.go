//go:build darwin || linux

package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os/exec"
	"sync/atomic"
	"time"
)

const brokerStarted = "started\n"

// os/exec copies the adapter's stdout on one goroutine. A partial frame,
// diagnostics or an early EOF must never count as a successful launch.
type brokerAcknowledgement struct {
	matched int
	ready   atomic.Bool
}

func (a *brokerAcknowledgement) Write(p []byte) (int, error) {
	for _, b := range p {
		if a.matched < 0 || a.matched == len(brokerStarted) {
			break
		}
		if brokerStarted[a.matched] != b {
			a.matched = -1
			break
		}
		a.matched++
		if a.matched == len(brokerStarted) {
			a.ready.Store(true)
		}
	}
	return len(p), nil
}

// An administrator stages approved files in the broker store, indexed by
// SHA-256. No controller-supplied file is ever opened by the broker.
type launchBroker struct {
	store   *BrokerSnapshotStore
	auth    *BrokerAuthorizer
	command string
	confirm func(context.Context, int, string, string) error
}

func (b launchBroker) serve(ctx context.Context, conn net.Conn, uid string) error {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	reader := NewBrokerFrameReader(conn)
	frame, err := ReadBrokerFrame(reader)
	if err != nil {
		return err
	}
	req, err := ParseBrokerWireRequest(frame, uid)
	if err != nil {
		return err
	}
	digest, err := hex.DecodeString(req.SnapshotID)
	if err != nil || len(digest) != sha256.Size || req.Operation != BrokerStart || req.ConfigurationID != "session" {
		return ErrBrokerUnauthorized
	}
	// Issue one grant per authenticated connection. The caller cannot choose
	// the user or collision domain. Verify the bytes again before execution.
	grant := SnapshotGrant{UserID: uid, ConfigurationID: req.ConfigurationID, SnapshotID: req.SnapshotID, ExpiresAt: time.Now().Add(5 * time.Second)}
	if err := b.auth.RegisterGrant(grant); err != nil {
		return err
	}
	auth, err := b.auth.Authorize(req)
	if err != nil {
		return err
	}
	launch, err := PrepareBrokerLaunch(b.auth, b.store, req.RequestID, auth)
	if err != nil {
		return err
	}
	defer func() {
		req.Operation = BrokerStop
		req.SnapshotID = ""
		_, _ = b.auth.Authorize(req)
	}()
	launch.Reader.Close()
	if launch.Snapshot.Digest() != req.SnapshotID {
		return ErrBrokerUnauthorized
	}
	_ = conn.SetDeadline(time.Time{})
	// The connection is the lease. Closing it (including on manager death)
	// cancels validation or capture and reaps the process before the next lease.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { _, _ = reader.ReadByte(); cancel() }()
	validate, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if err := exec.CommandContext(validate, b.command, "--dry-run", launch.Snapshot.path).Run(); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, b.command, launch.Snapshot.path)
	release, err := startLeasedCommand(cmd)
	if err != nil {
		return err
	}
	defer release()
	if err := b.confirm(ctx, cmd.Process.Pid, b.command, launch.Snapshot.path); err != nil {
		cancel()
		_ = cmd.Wait()
		return err
	}
	if _, err := io.WriteString(conn, brokerStarted); err != nil {
		cancel()
	}
	return cmd.Wait()
}

func approvedDigest(reader io.Reader, limit int64) (string, error) {
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(reader, limit+1))
	if err != nil {
		return "", err
	}
	if n == 0 || n > limit {
		return "", errors.New("invalid snapshot size")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
