package platform

// HIDKey translates USB HID Usage Tables, Keyboard/Keypad page 0x07.
// The same usage number on a different page has unrelated semantics.
func HIDKey(page, usage uint16) (KeyCode, bool) {
	if page != 0x07 || int(usage) >= len(keyboardUsages) {
		return 0, false
	}
	key := keyboardUsages[usage]
	return key, key != 0
}

var keyboardUsages = [...]KeyCode{
	0x04: KeyA, KeyB, KeyC, KeyD, KeyE, KeyF, KeyG, KeyH, KeyI, KeyJ, KeyK, KeyL, KeyM,
	KeyN, KeyO, KeyP, KeyQ, KeyR, KeyS, KeyT, KeyU, KeyV, KeyW, KeyX, KeyY, KeyZ,
	0x1e: Key1, Key2, Key3, Key4, Key5, Key6, Key7, Key8, Key9, Key0,
	0x28: KeyEnter, KeyEsc, KeyBackspace, KeyTab, KeySpace, KeyMinus, KeyEqual,
	KeyLeftBrace, KeyRightBrace, KeyBackslash, KeyBackslash, KeySemicolon,
	KeyApostrophe, KeyGrave, KeyComma, KeyDot, KeySlash, KeyCapsLock,
	0x3a: KeyF1, KeyF2, KeyF3, KeyF4, KeyF5, KeyF6, KeyF7, KeyF8, KeyF9, KeyF10, KeyF11, KeyF12,
	0x46: KeySysRq, KeyScrollLock, KeyPause, KeyInsert, KeyHome, KeyPageUp, KeyDelete,
	KeyEnd, KeyPageDown, KeyRight, KeyLeft, KeyDown, KeyUp,
	0x53: KeyNumLock, KeyKpSlash, KeyKpAsterisk, KeyKpMinus, KeyKpPlus, KeyKpEnter,
	KeyKp1, KeyKp2, KeyKp3, KeyKp4, KeyKp5, KeyKp6, KeyKp7, KeyKp8, KeyKp9, KeyKp0, KeyKpDot,
	0x64: Key102ND, KeyCompose,
	0x68: KeyF13, KeyF14, KeyF15, KeyF16, KeyF17, KeyF18, KeyF19, KeyF20, KeyF21, KeyF22, KeyF23, KeyF24,
	0x7f: KeyMute, KeyVolumeUp, KeyVolumeDown,
	0xe0: KeyLeftCtrl, KeyLeftShift, KeyLeftAlt, KeyLeftMeta, KeyRightCtrl, KeyRightShift, KeyRightAlt, KeyRightMeta,
}

// ScanCodeKey translates a Windows RAWKEYBOARD make code with its E0/E1
// prefix already separated. Break state is independent of physical identity.
func ScanCodeKey(makeCode uint16, prefix byte) (KeyCode, bool) {
	switch prefix {
	case 0:
		// The original AT set-1 range shares the evdev numbering.
		if (makeCode >= 1 && makeCode <= 0x53) || (makeCode >= 0x56 && makeCode <= 0x58) {
			return KeyCode(makeCode), true
		}
	case 0xe0:
		key, ok := extendedScanCodes[makeCode]
		return key, ok
	case 0xe1:
		if makeCode == 0x1d {
			return KeyPause, true
		}
	}
	return 0, false
}

var extendedScanCodes = map[uint16]KeyCode{
	0x10: KeyPreviousSong, 0x19: KeyNextSong, 0x1c: KeyKpEnter, 0x1d: KeyRightCtrl,
	0x20: KeyMute, 0x22: KeyPlayPause, 0x24: KeyStopCd, 0x2e: KeyVolumeDown,
	0x30: KeyVolumeUp, 0x35: KeyKpSlash, 0x37: KeySysRq, 0x38: KeyRightAlt,
	0x47: KeyHome, 0x48: KeyUp, 0x49: KeyPageUp, 0x4b: KeyLeft, 0x4d: KeyRight,
	0x4f: KeyEnd, 0x50: KeyDown, 0x51: KeyPageDown, 0x52: KeyInsert, 0x53: KeyDelete,
	0x5b: KeyLeftMeta, 0x5c: KeyRightMeta, 0x5d: KeyCompose,
}
