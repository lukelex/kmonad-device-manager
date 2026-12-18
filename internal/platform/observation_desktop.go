//go:build darwin || windows

package platform

import (
	"context"
	"errors"
	"time"
)

// A probe returns only whether one requested press occurred. No text, raw
// events, or history crosses the platform interface.
type desktopObserver string

func (defaultSystem) KeypressObserver(path string) (KeypressObserver, error) {
	if !observable(path) {
		return nil, errors.New("device is not observable")
	}
	return desktopObserver(path), nil
}

func (o desktopObserver) WaitForKeypress(ctx context.Context) error {
	return o.WaitForKeyCode(ctx, 0)
}

func (o desktopObserver) WaitForKeyCode(ctx context.Context, key KeyCode) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return waitForDesktopKey(ctx, string(o), key)
}

func (defaultSystem) KeyCapabilities(path string) ([]KeyCode, error) {
	if !observable(path) {
		return nil, errors.New("device is not observable")
	}
	usages, err := keyboardUsageSet(path)
	if err != nil {
		return nil, err
	}
	var codes []KeyCode
	for usage, present := range usages {
		if !present || usage < 4 {
			continue
		}
		code, known := HIDKey(7, uint16(usage))
		if !known {
			code = 0x8000 + KeyCode(usage)
		}
		codes = append(codes, code)
	}
	if len(codes) == 0 {
		return nil, errors.New("no keyboard capability descriptor")
	}
	return codes, nil
}
