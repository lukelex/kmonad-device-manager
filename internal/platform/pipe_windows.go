package platform

import (
	"errors"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func pipeIdentity() (string, *windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", nil, err
	}
	sid := user.User.Sid
	return `\\.\pipe\kmonad-device-manager-` + sid.String(), sid, nil
}

func (defaultSystem) APISocketPath() (string, error) {
	path, _, err := pipeIdentity()
	return path, err
}

type pipeListener struct{ net.Listener }

func (p pipeListener) Accept() (APIConnection, error) {
	return p.Listener.Accept()
}

func (defaultSystem) ListenAPISocket(path string) (APIListener, error) {
	expected, sid, err := pipeIdentity()
	if err != nil {
		return nil, err
	}
	if path != expected {
		return nil, errors.New("invalid local API pipe name")
	}
	// go-winio creates the first instance exclusively and rejects remote
	// clients. Only this SID may open the pipe or create further instances.
	listener, err := winio.ListenPipe(path, &winio.PipeConfig{
		SecurityDescriptor: "O:" + sid.String() + "D:P(A;;GA;;;" + sid.String() + ")",
	})
	if err != nil {
		return nil, err
	}
	return pipeListener{listener}, nil
}

func (defaultSystem) DialAPISocket(path string) (APIConnection, error) {
	expected, sid, err := pipeIdentity()
	if err != nil {
		return nil, err
	}
	if path != expected {
		return nil, errors.New("invalid local API pipe name")
	}
	timeout := 3 * time.Second
	conn, err := winio.DialPipe(path, &timeout)
	if err != nil {
		return nil, err
	}
	// The name is predictable. Authenticate the owner of the opened object
	// before handing the connection to the protocol layer.
	file, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		conn.Close()
		return nil, errors.New("API pipe has no verifiable handle")
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		conn.Close()
		return nil, err
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(sid) {
		conn.Close()
		return nil, errors.New("API pipe is not owned by the manager user")
	}
	return conn, nil
}
