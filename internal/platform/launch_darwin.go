package platform

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	launchRoot   = "/private/var/db/kdm-launch"
	launchSocket = "/private/var/run/kdm-launch.sock"
	launchBinary = launchRoot + "/kmonad"
	launchLimit  = 1 << 20
)

// The LaunchAgent invokes this binary like KMonad. Only the no-argument
// LaunchDaemon mode runs with privileges. Validation runs as the caller too,
// so unapproved edits cannot displace a healthy approved mapping.
func RunLaunchAdapter() error {
	if os.Geteuid() == 0 {
		if len(os.Args) != 1 {
			return ErrBrokerUnauthorized
		}
		return serveLaunchDaemon()
	}
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "--version" {
		return syscall.Exec(launchBinary, os.Args, os.Environ())
	}
	dry := len(args) == 2 && args[0] == "--dry-run"
	if !dry && len(args) != 1 {
		return ErrBrokerMalformedRequest
	}
	file, err := os.Open(args[len(args)-1])
	if err != nil {
		return err
	}
	digest, err := approvedDigest(file, launchLimit)
	file.Close()
	if err != nil {
		return err
	}
	uid := strconv.Itoa(os.Getuid())
	if _, err := os.Stat(filepath.Join(launchRoot, "allowed", uid, digest)); err != nil {
		return errors.New("snapshot has no administrator approval")
	}
	if dry {
		return syscall.Exec(launchBinary, os.Args, os.Environ())
	}
	parent := os.Getppid()
	if parent <= 1 {
		return ErrBrokerUnauthorized
	}
	conn, err := net.DialTimeout("unix", launchSocket, brokerConnectTimeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	req := BrokerWireRequest{Version: PrivilegedBrokerProtocolVersion, Operation: BrokerStart, RequestID: rand.Text(), ConfigurationID: "session", SnapshotID: digest}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(conn)
		_ = conn.SetReadDeadline(time.Now().Add(brokerReplyTimeout))
		if line, err := reader.ReadString('\n'); err != nil || line != brokerStarted {
			ended <- ErrBrokerUnauthorized
			return
		}
		if _, err := os.Stdout.WriteString(brokerStarted); err != nil {
			ended <- err
			return
		}
		_ = conn.SetReadDeadline(time.Time{})
		_, err := reader.ReadByte()
		ended <- err
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-ended:
			return err
		case <-tick.C:
			if os.Getppid() != parent {
				return errors.New("controller exited")
			}
		}
	}
}

// Start initially returns the lease shell's PID. Require exec of the
// administrator-installed KMonad with this snapshot before acknowledging.
func confirmBrokerExec(ctx context.Context, pid int, command, snapshot string) error {
	ctx, cancel := context.WithTimeout(ctx, brokerExecTimeout)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if recoveredCommandMatches(pid, command, snapshot) {
			return nil
		}
		if !(defaultSystem{}).PIDExists(pid) {
			return ErrProcessGone
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func serveLaunchDaemon() error {
	raw, err := os.ReadFile(launchRoot + "/uid")
	if err != nil {
		return err
	}
	uid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || uid <= 0 {
		return ErrBrokerUnauthorized
	}
	store, err := NewBrokerSnapshotStore(launchRoot+"/approved", launchLimit, nil)
	if err != nil {
		return err
	}
	b := launchBroker{store: store, auth: NewBrokerAuthorizer(nil), command: launchBinary, confirm: confirmBrokerExec}
	if err := os.Remove(launchSocket); err != nil && !os.IsNotExist(err) {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: launchSocket, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(launchSocket, 0600); err != nil {
		return err
	}
	if err := os.Chown(launchSocket, uid, -1); err != nil {
		return err
	}
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return err
		}
		if !launchPeer(conn, uid) || !consoleOwner(uid) {
			conn.Close()
			log.Print("rejected launch peer")
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if !consoleOwner(uid) {
						cancel()
						return
					}
				}
			}
		}()
		log.Printf("opening capture lease uid=%d", uid)
		err = b.serve(ctx, conn, strconv.Itoa(uid))
		cancel()
		log.Printf("closed capture lease uid=%d result=%v", uid, err)
	}
}

func consoleOwner(uid int) bool {
	info, err := os.Stat("/dev/console")
	return err == nil && int(info.Sys().(*syscall.Stat_t).Uid) == uid
}

func launchPeer(conn *net.UnixConn, uid int) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	err = raw.Control(func(fd uintptr) {
		cred, err := socketCredentials(int(fd))
		ok = err == nil && int(cred.Uid) == uid
	})
	return err == nil && ok
}
