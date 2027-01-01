//go:build linux

package platform

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type defaultSystem struct{}

func (defaultSystem) Supported() bool  { return true }
func (defaultSystem) Platform() string { return "linux" }
func (defaultSystem) PlatformVersion() string {
	var info unix.Utsname
	if unix.Uname(&info) != nil {
		return ""
	}
	return utsnameString(info.Release[:])
}
func (defaultSystem) Backend() string        { return "linux-evdev" }
func (defaultSystem) BackendVersion() string { return "evdev" }

func utsnameString(data []byte) string {
	for index, value := range data {
		if value == 0 {
			return string(data[:index])
		}
	}
	return string(data)
}

func (defaultSystem) KMonadAvailable(command string) bool {
	_, err := exec.LookPath(command)
	return err == nil && verifyEngine(command) == nil
}

func (defaultSystem) KMonadHelp(ctx context.Context, command string) (string, error) {
	if err := verifyEngine(command); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, command, "--help")
	cmd.WaitDelay = 100 * time.Millisecond
	data, err := cmd.Output()
	return string(data), err
}

func (defaultSystem) KMonadVersion(ctx context.Context, command string) (string, error) {
	if err := verifyEngine(command); err != nil {
		return "", err
	}
	output, err := exec.CommandContext(ctx, command, "--version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("run KMonad version command: %w", err)
	}
	return strings.TrimSpace(string(output)), nil
}

func (system defaultSystem) StartKMonad(command string, arguments []string, stdout, stderr io.Writer) (ChildProcess, error) {
	return system.startEngine(command, arguments, nil, stdout, stderr)
}

func (system defaultSystem) StartControlled(command string, args []string, stdin *os.File, stdout, stderr io.Writer) (ChildProcess, error) {
	return system.startEngine(command, args, stdin, stdout, stderr)
}

func (defaultSystem) ReportContext(ctx context.Context, args []string, send func(string)) error {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	lines := bufio.NewScanner(output)
	for lines.Scan() {
		send(lines.Text())
	}
	_ = output.Close()
	if lines.Err() != nil {
		_ = cmd.Process.Kill()
	}
	return errors.Join(lines.Err(), cmd.Wait())
}

func (system defaultSystem) startEngine(command string, arguments []string, input *os.File, stdout, stderr io.Writer) (ChildProcess, error) {
	if err := verifyEngine(command); err != nil {
		return nil, err
	}
	child := exec.Command(command, arguments...)
	if input != nil {
		child.Stdin = input
	}
	child.Stdout, child.Stderr = stdout, stderr
	var capture *grabDiagnostic
	if (input != nil || len(arguments) == 1 && arguments[0] != "--version") && engineSHA256 != "" {
		capture = &grabDiagnostic{}
		if stderr != nil {
			child.Stderr = io.MultiWriter(capture, stderr)
		} else {
			child.Stderr = capture
		}
		child.WaitDelay = 2 * time.Second
	}
	system.ConfigureChild(child)
	if err := child.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, ErrCommandNotFound
		}
		return nil, err
	}
	return linuxChildProcess{command: child, capture: capture}, nil
}

var (
	cgroupMkdir     = os.Mkdir
	cgroupStat      = os.Stat
	cgroupWriteFile = os.WriteFile
)

var (
	inputSysfsRoot                    = "/sys/class/input"
	inputDeviceRoot                   = "/dev/input"
	deviceStat                        = statPath
	openDevice                        = os.Open
	inputBackend    linuxInputBackend = sysfsInputBackend{}
)

// The pinned engine reports EBUSY as a Haskell IOError. Keep only a bounded
// startup prefix; never expose raw device paths from stderr in status.
type grabDiagnostic struct{ strings.Builder }

func (d *grabDiagnostic) Write(p []byte) (int, error) {
	if remaining := 4096 - d.Len(); remaining > 0 {
		d.Builder.Write(p[:min(len(p), remaining)])
	}
	return len(p), nil
}

type linuxChildProcess struct {
	command *exec.Cmd
	capture *grabDiagnostic
}

func (process linuxChildProcess) PID() int {
	if process.command == nil || process.command.Process == nil {
		return 0
	}
	return process.command.Process.Pid
}

func (process linuxChildProcess) Wait() error {
	err := process.command.Wait()
	if err != nil && process.capture != nil {
		message := process.capture.String()
		if strings.Contains(message, "Could not perform IOCTL grab") && strings.Contains(message, "resource busy") {
			return fmt.Errorf("keyboard busy: another process holds the input device: %w", err)
		}
	}
	return err
}

type linuxKeypressObserver struct{ file *os.File }

// linuxInputBackend separates sysfs discovery and evdev observation from the
// rest of the Linux platform implementation. Tests replace it with fixtures so
// they never need a host keyboard or readable /dev/input node.
type linuxInputBackend interface {
	ListKeyboards() ([]KeyboardDevice, error)
	KeypressObserver(path string) (KeypressObserver, error)
	KeyCapabilities(path string) ([]KeyCode, error)
}

type sysfsInputBackend struct{}

func (defaultSystem) ConfigHome() string {
	if value := os.Getenv("XDG_CONFIG_HOME"); value != "" {
		return value
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config")
}

func (defaultSystem) RuntimeDir() (string, error) {
	if base := os.Getenv("XDG_RUNTIME_DIR"); base != "" {
		return base, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "kmonad-device-manager"), nil
}

func (defaultSystem) StateDir() (string, error) {
	if base := os.Getenv("STATE_DIRECTORY"); base != "" {
		return base, nil
	}
	if base := os.Getenv("XDG_STATE_HOME"); base != "" {
		return filepath.Join(base, "kmonad-device-manager"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "kmonad-device-manager"), nil
}

func (system defaultSystem) APISocketPath() (string, error) {
	base, err := system.RuntimeDir()
	if err != nil {
		return "", err
	}
	if os.Getenv("XDG_RUNTIME_DIR") == "" {
		return filepath.Join(base, "api.sock"), nil
	}
	info, err := os.Stat(base)
	if err != nil {
		return "", fmt.Errorf("inspect runtime directory: %w", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("runtime directory is not private to the manager user")
	}
	directory := filepath.Join(base, "kmonad-device-manager")
	if err := os.Mkdir(directory, 0o700); err != nil && !os.IsExist(err) {
		return "", fmt.Errorf("create API directory: %w", err)
	}
	info, err = os.Lstat(directory)
	if err != nil {
		return "", fmt.Errorf("inspect API directory: %w", err)
	}
	stat, ok = info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || stat.Uid != uint32(os.Geteuid()) {
		return "", fmt.Errorf("API directory is not owned by the manager user")
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return "", fmt.Errorf("secure API directory: %w", err)
	}
	return filepath.Join(directory, "api.sock"), nil
}

func (defaultSystem) DeviceAvailability(path string) DeviceAvailability {
	return deviceAvailability(path)
}

func deviceAvailability(path string) DeviceAvailability {
	stat, err := deviceStat(path)
	if os.IsNotExist(err) {
		return DeviceDisconnected
	}
	if err != nil {
		return DeviceInaccessible
	}
	if stat.Mode&syscall.S_IFMT != syscall.S_IFCHR {
		return DeviceUnsupported
	}
	file, err := openDevice(path)
	if err != nil {
		return DeviceInaccessible
	}
	if file.Close() != nil {
		return DeviceInaccessible
	}
	return DeviceConnected
}

func (defaultSystem) uinputReady(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	return file.Close() == nil
}

func (defaultSystem) Features() Features {
	return Features{Description: "Linux evdev", Discovery: true, Identification: true, InputScan: true,
		Validation: true, Rendering: true, Adoption: true, DeviceFile: true,
		PerDevice: true, IndependentKeyboards: true, Hotplug: true}
}

func (system defaultSystem) Readiness() []ReadinessCheck {
	check := func(ok bool, success, failure string) ReadinessCheck {
		if ok {
			return ReadinessCheck{Ready: true, Summary: success}
		}
		return ReadinessCheck{Summary: failure}
	}
	return []ReadinessCheck{
		check(system.inGroup("input"), "Group membership: input", "Group membership: input is missing"),
		check(system.inGroup("uinput"), "Group membership: uinput", "Group membership: uinput is missing"),
		check(system.uinputModuleLoaded(), "Kernel module: uinput is loaded", "Kernel module: uinput is not loaded"),
		check(system.uinputReady("/dev/uinput"), "Device access: /dev/uinput is readable and writable", "Device access: /dev/uinput is unavailable or inaccessible"),
	}
}

func (defaultSystem) uinputModuleLoaded() bool {
	_, err := os.Stat("/sys/module/uinput")
	return err == nil
}

func (s defaultSystem) WorldWritable(path string) (bool, error) {
	info, err := s.FileSignature(path)
	return info.WorldWritable(), err
}

func (s FileSignature) WorldWritable() bool {
	return s.mode&0o002 != 0
}

// Like os.Stat, follow symlinks and retry interrupted calls. Keep the
// metadata on the stack when only individual stat fields are needed.
func statPath(path string) (syscall.Stat_t, error) {
	var stat syscall.Stat_t
	for {
		err := syscall.Stat(path, &stat)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return stat, &os.PathError{Op: "stat", Path: path, Err: err}
		}
		return stat, nil
	}
}

func (defaultSystem) DeviceID(path string) (string, error) {
	stat, err := statPath(path)
	if err != nil {
		return "", err
	}
	if stat.Mode&syscall.S_IFMT != syscall.S_IFCHR {
		return "", fmt.Errorf("not a character device")
	}
	return strconv.FormatUint(uint64(stat.Rdev), 10), nil
}

func (defaultSystem) FileSignature(path string) (FileSignature, error) {
	stat, err := statPath(path)
	if err != nil {
		return FileSignature{}, err
	}
	return FileSignature{
		Device: uint64(stat.Dev), Inode: uint64(stat.Ino),
		MultipleLinks: stat.Nlink > 1,
		Modified:      stat.Mtim.Nano(), Size: stat.Size, mode: uint32(stat.Mode),
	}, nil
}

func (defaultSystem) inGroup(name string) bool {
	group, err := user.LookupGroup(name)
	if err != nil {
		return false
	}
	wanted, err := strconv.Atoi(group.Gid)
	if err != nil {
		return false
	}
	groups, err := os.Getgroups()
	if err != nil {
		return false
	}
	for _, groupID := range groups {
		if groupID == wanted {
			return true
		}
	}
	return false
}

func (defaultSystem) ListKeyboards() ([]KeyboardDevice, error) {
	return inputBackend.ListKeyboards()
}

func (sysfsInputBackend) ListKeyboards() ([]KeyboardDevice, error) {
	entries, err := os.ReadDir(inputSysfsRoot)
	if err != nil {
		return nil, err
	}
	devices := make([]KeyboardDevice, 0)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "event") {
			continue
		}
		path := filepath.Join(inputSysfsRoot, entry.Name(), "device")
		keys, err := readAttribute(filepath.Join(path, "capabilities", "key"))
		if err != nil || !keyboardCapabilities(string(keys)) {
			continue
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		device := KeyboardDevice{
			sysfsPath:    resolved,
			NodePath:     filepath.Join(inputDeviceRoot, entry.Name()),
			Availability: deviceAvailability(filepath.Join(inputDeviceRoot, entry.Name())),
			DisplayName:  strings.TrimSpace(readOptionalFile(filepath.Join(path, "name"))),
			Virtual:      strings.Contains(filepath.ToSlash(resolved), "/devices/virtual/"),
		}
		device.Vendor, device.Product, device.Serial = inputMetadata(resolved)
		device.FallbackIdentity = "topology:" + resolved
		if device.Serial != "" {
			device.Identity = "serial:" + device.Vendor + ":" + device.Product + ":" + device.Serial
			device.IdentityStability = "serial"
		} else {
			device.Identity = device.FallbackIdentity
			device.IdentityStability = "topology"
		}
		if iface, number := usbInputInterface(resolved); iface != "" {
			// HID instance and input numbers are allocated anew on every plug.
			// Anchor at the USB device and distinguish its input collections.
			parent := filepath.Dir(iface)
			suffix := fmt.Sprintf(":if%s:%q", number, device.DisplayName)
			device.Serial = strings.TrimSpace(readOptionalFile(filepath.Join(parent, "serial")))
			if device.Serial != "" {
				device.Identity = fmt.Sprintf("usb:%s:%s:%q%s", device.Vendor, device.Product, device.Serial, suffix)
				device.IdentityStability = "serial"
			} else {
				device.Identity = "topology:" + parent + suffix
				device.IdentityStability = "topology"
			}
		}
		if device.DisplayName == "" {
			device.DisplayName = entry.Name()
		}
		devices = append(devices, device)
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].Identity < devices[j].Identity })
	return devices, nil
}

func usbInputInterface(path string) (string, string) {
	for dir := path; dir != "" && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		number := strings.TrimSpace(readOptionalFile(filepath.Join(dir, "bInterfaceNumber")))
		if number != "" {
			return dir, number
		}
	}
	return "", ""
}

// Stop at the nearest USB interface: a hub higher in the sysfs tree can
// contain several independent keyboards, including identical models.
func (defaultSystem) KeyboardParent(device KeyboardDevice) USBKeyboardParent {
	if dir, number := usbInputInterface(device.sysfsPath); dir != "" {
		parent := filepath.Dir(dir)
		entries, err := os.ReadDir(parent)
		if err != nil {
			return USBKeyboardParent{}
		}
		result := USBKeyboardParent{Identity: parent, Name: strings.TrimSpace(readOptionalFile(filepath.Join(parent, "product"))), InterfaceNumber: number}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			attr := func(name string) string {
				return strings.TrimSpace(readOptionalFile(filepath.Join(parent, entry.Name(), name)))
			}
			if n := attr("bInterfaceNumber"); n != "" {
				result.Interfaces = append(result.Interfaces, USBInterface{Number: n, Class: attr("bInterfaceClass"), Subclass: attr("bInterfaceSubClass"), Protocol: attr("bInterfaceProtocol")})
			}
		}
		sort.Slice(result.Interfaces, func(i, j int) bool { return result.Interfaces[i].Number < result.Interfaces[j].Number })
		return result
	}
	return USBKeyboardParent{}
}

func (defaultSystem) KeypressObserver(path string) (KeypressObserver, error) {
	return inputBackend.KeypressObserver(path)
}

func (sysfsInputBackend) KeypressObserver(path string) (KeypressObserver, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &linuxKeypressObserver{file: file}, nil
}

// The evdev EV_KEY event type and the maximum key code from the Linux input
// event codes ABI. The EVIOCGBIT bit field always covers codes 0..KEY_MAX.
const (
	evKeyType       = 0x01
	keyEventCodeMax = 767 // KEY_MAX: 0x2ff
)

// Linux _IOC encoding field positions, from include/uapi/asm-generic/ioctl.h.
const (
	iocNrBits    = 8
	iocTypeBits  = 8
	iocSizeBits  = 14
	iocRead      = 2 // _IOC_READ
	iocNrShift   = 0
	iocTypeShift = iocNrBits
	iocSizeShift = iocNrBits + iocTypeBits
	iocDirShift  = iocNrBits + iocTypeBits + iocSizeBits
)

func (defaultSystem) KeyCapabilities(path string) ([]KeyCode, error) {
	return inputBackend.KeyCapabilities(path)
}

// KeyCapabilities reads the device's EV_KEY capability array through
// EVIOCGBIT(EV_KEY, size). The node is opened read-only; this never consumes,
// intercepts, or grabs input. The request uses the standard Linux _IOC
// encoding: _IOC(_IOC_READ, 'E', EV_KEY, size).
func (sysfsInputBackend) KeyCapabilities(path string) ([]KeyCode, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	wordBytes := int(unsafe.Sizeof(uintptr(0)))
	words := (keyEventCodeMax + wordBytes*8) / (wordBytes * 8)
	bitfield := make([]uintptr, words)
	request := uintptr(iocRead)<<iocDirShift |
		uintptr('E')<<iocTypeShift |
		uintptr(evKeyType)<<iocNrShift |
		uintptr(words*wordBytes)<<iocSizeShift
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, file.Fd(), request, uintptr(unsafe.Pointer(&bitfield[0]))); errno != 0 {
		return nil, errno
	}
	return keyCodesFromBitfield(bitfield), nil
}

// keyCodesFromBitfield expands an EVIOCGBIT word array into the set of key
// codes whose bit is set. Code 0 (KEY_RESERVED) is never reported.
func keyCodesFromBitfield(words []uintptr) []KeyCode {
	bitsPerWord := uint(unsafe.Sizeof(uintptr(0)) * 8)
	codes := make([]KeyCode, 0, len(words)*int(bitsPerWord)/8)
	for wordIndex, word := range words {
		for bit := 0; bit < int(bitsPerWord); bit++ {
			code := wordIndex*int(bitsPerWord) + bit
			if code == 0 || code > keyEventCodeMax || word&(uintptr(1)<<uint(bit)) == 0 {
				continue
			}
			codes = append(codes, KeyCode(code))
		}
	}
	return codes
}

func (defaultSystem) KMonadForms() KMonadForms {
	return KMonadForms{ExactInput: "device-file", Output: "uinput-sink"}
}

func (system defaultSystem) RenderKMonadInput(path string) (string, error) {
	if availability := deviceAvailability(path); availability != DeviceConnected {
		return "", fmt.Errorf("input device is %s", availability)
	}
	return "input (" + system.KMonadForms().ExactInput + " " + strconv.Quote(path) + ")", nil
}

func (system defaultSystem) RenderKMonadDefcfg(inputPath, outputName string) (string, error) {
	input, err := system.RenderKMonadInput(inputPath)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(outputName) == "" {
		return "", fmt.Errorf("KMonad output name is empty")
	}
	return "(defcfg\n  " + input + "\n  output (" + system.KMonadForms().Output + " " + strconv.Quote(outputName) + ")\n)", nil
}

func (observer *linuxKeypressObserver) WaitForKeypress(ctx context.Context) error {
	return observer.wait(ctx, containsKeypress)
}

func (observer *linuxKeypressObserver) WaitForKeyCode(ctx context.Context, code KeyCode) error {
	return observer.wait(ctx, func(data []byte, timevalSize int) bool {
		return containsKeyCode(data, timevalSize, code)
	})
}

type eventMatcher func(data []byte, timevalSize int) bool

func (observer *linuxKeypressObserver) wait(ctx context.Context, matches eventMatcher) error {
	if observer == nil || observer.file == nil {
		return ErrProcessGone
	}
	defer observer.file.Close()
	fd := int(observer.file.Fd())
	if err := unix.SetNonblock(fd, true); err != nil {
		return err
	}
	timevalSize := int(unsafe.Sizeof(unix.Timeval{}))
	eventSize := timevalSize + 8
	buffer := make([]byte, eventSize*16)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		_, err := unix.Poll(poll, 100)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return err
		}
		if poll[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return ErrProcessGone
		}
		if poll[0].Revents&unix.POLLIN == 0 {
			continue
		}
		count, err := unix.Read(fd, buffer)
		if err != nil {
			if err == unix.EAGAIN || err == unix.EWOULDBLOCK || err == unix.EINTR {
				continue
			}
			return err
		}
		if matches(buffer[:count], timevalSize) {
			return nil
		}
	}
}

func containsKeypress(data []byte, timevalSize int) bool {
	eventSize := timevalSize + 8
	for offset := 0; offset+eventSize <= len(data); offset += eventSize {
		event := data[offset : offset+eventSize]
		if binary.NativeEndian.Uint16(event[timevalSize:]) == unix.EV_KEY && binary.NativeEndian.Uint32(event[timevalSize+4:]) == 1 {
			return true
		}
	}
	return false
}

func containsKeyCode(data []byte, timevalSize int, code KeyCode) bool {
	eventSize := timevalSize + 8
	for offset := 0; offset+eventSize <= len(data); offset += eventSize {
		event := data[offset : offset+eventSize]
		if binary.NativeEndian.Uint16(event[timevalSize:]) == unix.EV_KEY &&
			binary.NativeEndian.Uint16(event[timevalSize+2:]) == uint16(code) &&
			binary.NativeEndian.Uint32(event[timevalSize+4:]) == 1 {
			return true
		}
	}
	return false
}

func keyboardCapabilities(value string) bool {
	return inputCapabilitySet(value, 30) && inputCapabilitySet(value, 44)
}

func inputCapabilitySet(value string, code int) bool {
	words := strings.Fields(value)
	word := code / 32
	if word >= len(words) {
		return false
	}
	parsed, err := strconv.ParseUint(words[len(words)-1-word], 16, 64)
	return err == nil && parsed&(uint64(1)<<uint(code%32)) != 0
}

func inputMetadata(path string) (vendor, product, serial string) {
	for current := path; current != "/" && current != "."; current = filepath.Dir(current) {
		if vendor == "" {
			vendor = strings.TrimSpace(readOptionalFile(filepath.Join(current, "id", "vendor")))
		}
		if product == "" {
			product = strings.TrimSpace(readOptionalFile(filepath.Join(current, "id", "product")))
		}
		if serial == "" {
			serial = strings.TrimSpace(readOptionalFile(filepath.Join(current, "serial")))
		}
		if vendor != "" || product != "" || serial != "" {
			return
		}
	}
	return
}

func readOptionalFile(path string) string {
	data, _ := readAttribute(path)
	return string(data)
}

// sysfs typically advertises a page for even a few bytes of text. Start
// small instead of sizing the buffer from stat, but still read through EOF.
func readAttribute(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func (defaultSystem) ConfigureChild(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}

func (defaultSystem) TerminationSignals() []os.Signal {
	return []os.Signal{syscall.SIGINT, syscall.SIGTERM}
}

func procPath(pid int, name string) string {
	return filepath.Join("/proc", strconv.Itoa(pid), name)
}

func processArguments(pid int) ([]string, error) {
	data, err := os.ReadFile(procPath(pid, "cmdline"))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("process has no command arguments")
	}
	arguments := strings.Split(string(data), "\x00")
	if arguments[len(arguments)-1] == "" {
		arguments = arguments[:len(arguments)-1]
	}
	if len(arguments) == 0 {
		return nil, fmt.Errorf("process has no command arguments")
	}
	return arguments, nil
}

func (defaultSystem) ManagerProcessExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	data, err := os.ReadFile(procPath(pid, "cmdline"))
	return err == nil && strings.Contains(string(data), "kmonad-device-manager")
}

func (defaultSystem) PIDExists(pid int) bool {
	if pid <= 0 {
		return false
	}
	return (defaultSystem{}).ProcessState(pid) != "" && (defaultSystem{}).ProcessState(pid) != "Z"
}

func (defaultSystem) ProcessStartTime(pid int) uint64 {
	data, err := os.ReadFile(procPath(pid, "stat"))
	if err != nil {
		return 0
	}
	end := strings.LastIndex(string(data), ") ")
	if end < 0 {
		return 0
	}
	fields := strings.Fields(string(data)[end+2:])
	if len(fields) <= 19 {
		return 0
	}
	value, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0
	}
	return value
}

func (defaultSystem) ProcessState(pid int) string {
	data, err := os.ReadFile(procPath(pid, "stat"))
	if err != nil {
		return ""
	}
	end := strings.LastIndex(string(data), ") ")
	if end < 0 {
		return ""
	}
	fields := strings.Fields(string(data)[end+2:])
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func (defaultSystem) ProcessCommandLine(pid int) string {
	data, err := os.ReadFile(procPath(pid, "cmdline"))
	if err != nil {
		return ""
	}
	return string(data)
}

func resolvePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func samePath(left, right string) bool {
	if left == right {
		return true
	}
	resolvedLeft, leftErr := resolvePath(left)
	resolvedRight, rightErr := resolvePath(right)
	return leftErr == nil && rightErr == nil && resolvedLeft == resolvedRight
}

func resolveExecutable(command string) (string, error) {
	path, err := exec.LookPath(command)
	if err != nil {
		return "", err
	}
	return resolvePath(path)
}

func shebangArguments(path string) ([]string, bool) {
	file, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(bufio.NewReader(file), 256))
	if err != nil {
		return nil, false
	}
	line := strings.SplitN(string(data), "\n", 2)[0]
	if !strings.HasPrefix(line, "#!") {
		return nil, false
	}
	fields := strings.Fields(strings.TrimSpace(strings.TrimPrefix(line, "#!")))
	return fields, len(fields) > 0
}

func (defaultSystem) ProcessMatchesCommand(pid int, command, config string) bool {
	arguments, err := processArguments(pid)
	if err != nil {
		return false
	}
	resolvedCommand, err := resolveExecutable(command)
	if err != nil {
		return false
	}
	actualExecutable, err := os.Readlink(procPath(pid, "exe"))
	if err != nil {
		return false
	}
	actualExecutable, err = resolvePath(actualExecutable)
	if err != nil {
		return false
	}
	argumentMatches := func(actual string) bool {
		return actual == command || actual == resolvedCommand || samePath(actual, resolvedCommand)
	}
	if n := len(arguments); n >= 5 && arguments[n-4] == "--control" && arguments[n-3] == "--state-file" && filepath.IsAbs(arguments[n-2]) && arguments[n-1] == config {
		arguments = append(arguments[:n-4], config)
	} else if n >= 3 && arguments[n-2] == "--control" && arguments[n-1] == config {
		arguments = append(arguments[:n-2], config)
	}
	if n := len(arguments); n >= 3 && arguments[n-2] == "--status-json" && arguments[n-1] == config {
		arguments = append(arguments[:n-2], config)
	}
	if len(arguments) == 2 && arguments[1] == config && argumentMatches(arguments[0]) {
		return actualExecutable == resolvedCommand
	}
	interpreter, script := shebangArguments(resolvedCommand)
	if !script || len(interpreter) == 0 {
		return false
	}
	resolvedInterpreter := ""
	if filepath.Base(interpreter[0]) == "env" {
		for _, argument := range interpreter[1:] {
			if !strings.HasPrefix(argument, "-") {
				resolved, resolveErr := resolveExecutable(argument)
				if resolveErr != nil {
					return false
				}
				interpreter = []string{argument}
				resolvedInterpreter = resolved
				break
			}
		}
	}
	if resolvedInterpreter == "" {
		var resolveErr error
		resolvedInterpreter, resolveErr = resolvePath(interpreter[0])
		if resolveErr != nil {
			return false
		}
	}
	if len(arguments) != len(interpreter)+2 || arguments[len(arguments)-1] != config || !argumentMatches(arguments[len(interpreter)]) {
		return false
	}
	for index, expected := range interpreter {
		if index == 0 {
			if !samePath(arguments[index], expected) {
				return false
			}
		} else if arguments[index] != expected {
			return false
		}
	}
	return actualExecutable == resolvedInterpreter
}

type linuxProcessHandle struct{ file *os.File }

func (*linuxProcessHandle) processHandle() {}

func (handle *linuxProcessHandle) Close() error {
	if handle == nil || handle.file == nil {
		return nil
	}
	err := handle.file.Close()
	handle.file = nil
	return err
}

func (defaultSystem) StartedProcess(pid int) ProcessInfo {
	groupID, _ := syscall.Getpgid(pid)
	info := ProcessInfo{StartTick: (defaultSystem{}).ProcessStartTime(pid), GroupID: groupID}
	if fd, err := unix.PidfdOpen(pid, 0); err == nil {
		info.Handle = &linuxProcessHandle{file: os.NewFile(uintptr(fd), "pidfd")}
	}
	return info
}

func linuxSignal(signal Signal) syscall.Signal {
	switch signal {
	case SignalInterrupt:
		return syscall.SIGINT
	case SignalKill:
		return syscall.SIGKILL
	default:
		return syscall.SIGTERM
	}
}

func (system defaultSystem) ProcessResponsive(pid int) bool {
	switch system.ProcessState(pid) {
	case "", "Z", "D":
		return false
	default:
		return true
	}
}

func (system defaultSystem) SignalChild(pid int, info ProcessInfo, signal Signal) error {
	if pid <= 0 || (info.StartTick != 0 && system.ProcessStartTime(pid) != info.StartTick) {
		return ErrProcessGone
	}
	// ConfigureChild gives every child its own group. Never trust a different
	// group ID from a persisted status record.
	if info.GroupID == pid || info.GroupID == 0 {
		if err := system.SignalProcessGroup(pid, signal); err == nil {
			return nil
		}
	}
	if info.Handle != nil {
		if err := system.SignalProcessHandle(info.Handle, signal); err == nil || errors.Is(err, ErrProcessGone) {
			return err
		}
	}
	if info.StartTick != 0 && system.ProcessStartTime(pid) != info.StartTick {
		return ErrProcessGone
	}
	return system.SignalProcess(pid, signal)
}

func (system defaultSystem) CleanupDescendants(pid int, info ProcessInfo) error {
	if pid <= 0 || (info.GroupID != 0 && info.GroupID != pid) || system.ProcessStartTime(pid) != 0 {
		return ErrProcessGone
	}
	return system.SignalProcessGroup(pid, SignalKill)
}

func (defaultSystem) SignalProcessGroup(groupID int, signal Signal) error {
	if groupID <= 0 {
		return ErrProcessGone
	}
	if err := syscall.Kill(-groupID, linuxSignal(signal)); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return ErrProcessGone
		}
		return err
	}
	return nil
}

func (defaultSystem) SignalProcessHandle(handle ProcessHandle, signal Signal) error {
	pidfd, ok := handle.(*linuxProcessHandle)
	if !ok || pidfd == nil || pidfd.file == nil {
		return fmt.Errorf("invalid process handle")
	}
	if err := unix.PidfdSendSignal(int(pidfd.file.Fd()), unix.Signal(linuxSignal(signal)), nil, 0); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return ErrProcessGone
		}
		return err
	}
	return nil
}

func (defaultSystem) SignalProcess(pid int, signal Signal) error {
	if pid <= 0 {
		return ErrProcessGone
	}
	if err := syscall.Kill(pid, linuxSignal(signal)); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return ErrProcessGone
		}
		return err
	}
	return nil
}

func (system defaultSystem) ResourcePolicy() ResourcePolicy {
	root := os.Getenv("KMONAD_CGROUP_ROOT")
	if root == "" {
		return nil
	}
	memory, cpu := os.Getenv("KMONAD_PROCESS_MEMORY_MAX"), os.Getenv("KMONAD_PROCESS_CPU_MAX")
	return func(name string, pid int) (func() error, error) {
		path, err := system.configureCgroup(root, name, pid, memory, cpu)
		if err != nil {
			return nil, err
		}
		return func() error { return system.cleanupCgroup(path) }, nil
	}
}

func (defaultSystem) configureCgroup(root, name string, pid int, memoryMax, cpuMax string) (string, error) {
	if root == "" {
		return "", nil
	}
	path := filepath.Join(root, name)
	created := false
	if err := cgroupMkdir(path, 0o755); err != nil {
		if !os.IsExist(err) {
			return "", err
		}
	} else {
		created = true
	}
	completed := false
	defer func() {
		if !completed && created {
			_ = (defaultSystem{}).cleanupCgroup(path)
		}
	}()
	for _, limit := range []struct {
		name  string
		value string
	}{
		{name: "memory.max", value: memoryMax},
		{name: "cpu.max", value: cpuMax},
	} {
		if limit.value == "" {
			continue
		}
		limitPath := filepath.Join(path, limit.name)
		if _, err := cgroupStat(limitPath); err != nil {
			return "", fmt.Errorf("%s is unavailable: %w", limit.name, err)
		}
		if err := cgroupWriteFile(limitPath, []byte(limit.value+"\n"), 0o600); err != nil {
			return "", err
		}
	}
	procs := filepath.Join(path, "cgroup.procs")
	if _, err := cgroupStat(procs); err != nil {
		return "", fmt.Errorf("cgroup.procs is unavailable: %w", err)
	}
	if err := cgroupWriteFile(procs, []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		return "", err
	}
	completed = true
	return path, nil
}

func (defaultSystem) cleanupCgroup(path string) error {
	if path == "" {
		return nil
	}
	killPath := filepath.Join(path, "cgroup.kill")
	if _, err := os.Stat(killPath); err == nil {
		if err := os.WriteFile(killPath, []byte("1\n"), 0o600); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	deadline := time.Now().Add(100 * time.Millisecond)
	for {
		data, err := os.ReadFile(filepath.Join(path, "cgroup.procs"))
		if os.IsNotExist(err) {
			return os.Remove(path)
		}
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(data)) == "" {
			return os.Remove(path)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("cgroup still contains processes")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (defaultSystem) UserServiceStatus(name string) (available, enabled, active bool) {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false, false, false
	}
	return true,
		exec.Command("systemctl", "--user", "is-enabled", name).Run() == nil,
		exec.Command("systemctl", "--user", "is-active", name).Run() == nil
}

func (defaultSystem) NotifyReady()    { notifySystemd("READY=1\nSTATUS=KMonad device manager is running") }
func (defaultSystem) NotifyProgress() { notifySystemd("WATCHDOG=1") }

func notifySystemd(message string) {
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return
	}
	if strings.HasPrefix(socket, "@") {
		socket = "\x00" + socket[1:]
	}
	connection, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return
	}
	defer connection.Close()
	_, _ = connection.Write([]byte(message + "\n"))
}

func (defaultSystem) WatchdogInterval() time.Duration {
	usec, err := strconv.ParseInt(os.Getenv("WATCHDOG_USEC"), 10, 64)
	if err != nil || usec <= 0 || os.Getenv("NOTIFY_SOCKET") == "" {
		return 0
	}
	return time.Duration(usec) * time.Microsecond
}

func socketCredentials(fd int) (*unix.Ucred, error) {
	return unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
}
