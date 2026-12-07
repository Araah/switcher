//go:build windows

package w32

import (
	"errors"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	VK_BACK     = 0x08
	VK_TAB      = 0x09
	VK_RETURN   = 0x0D
	VK_SHIFT    = 0x10
	VK_CONTROL  = 0x11
	VK_MENU     = 0x12
	VK_CAPITAL  = 0x14
	VK_ESCAPE   = 0x1B
	VK_SPACE    = 0x20
	VK_LWIN     = 0x5B
	VK_RWIN     = 0x5C
	VK_NUMPAD0  = 0x60
	VK_DIVIDE   = 0x6F
	VK_LSHIFT   = 0xA0
	VK_RSHIFT   = 0xA1
	VK_LCONTROL = 0xA2
	VK_RCONTROL = 0xA3
	VK_LMENU    = 0xA4
	VK_RMENU    = 0xA5

	INPUT_KEYBOARD     = 1
	KEYEVENTF_KEYUP    = 0x0002
	KEYEVENTF_UNICODE  = 0x0004
	MAPVK_VK_TO_VSC    = 0
	MAPVK_VSC_TO_VK_EX = 3

	LOCALE_SNAME                 = 0x5C
	LOCALE_SLOCALIZEDDISPLAYNAME = 0x02
)

const (
	toUnicodeNoChange    = 4
	modifierPollInterval = 15 * time.Millisecond
)

type keyboardInput struct {
	Type      uint32
	_         uint32
	VK        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
	_         [8]byte
}

func keyEvent(vk, scan uint16, flags uint32) keyboardInput {
	return keyboardInput{Type: INPUT_KEYBOARD, VK: vk, Scan: scan, Flags: flags}
}

func withModifier(modifier, vk uint16) []keyboardInput {
	return []keyboardInput{
		keyEvent(modifier, 0, 0),
		keyEvent(vk, 0, 0),
		keyEvent(vk, 0, KEYEVENTF_KEYUP),
		keyEvent(modifier, 0, KEYEVENTF_KEYUP),
	}
}

func sendInputs(inputs []keyboardInput) error {
	if len(inputs) == 0 {
		return nil
	}
	sent := user("SendInput", uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	if int(sent) != len(inputs) {
		return errors.New("SendInput blocked")
	}
	return nil
}

func KeyDown(vk int) bool {
	return user("GetAsyncKeyState", uintptr(vk))&0x8000 != 0
}

func CapsLockOn() bool {
	return user("GetKeyState", VK_CAPITAL)&1 != 0
}

func modifiersHeld() bool {
	return KeyDown(VK_CONTROL) || KeyDown(VK_MENU) || KeyDown(VK_LWIN) || KeyDown(VK_RWIN)
}

func ShortcutHeld() bool {
	altGr := KeyDown(VK_RMENU)
	ctrl := KeyDown(VK_CONTROL) && !altGr
	alt := KeyDown(VK_LMENU)
	win := KeyDown(VK_LWIN) || KeyDown(VK_RWIN)
	return ctrl || alt || win
}

func WaitModifiersReleased(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for (modifiersHeld() || KeyDown(VK_SHIFT)) && time.Now().Before(deadline) {
		time.Sleep(modifierPollInterval)
	}
}

func SendKey(vk uint16, times int) error {
	var inputs []keyboardInput
	for range times {
		inputs = append(inputs, keyEvent(vk, 0, 0), keyEvent(vk, 0, KEYEVENTF_KEYUP))
	}
	return sendInputs(inputs)
}

func SendText(text string) error {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var inputs []keyboardInput
	for _, unit := range utf16.Encode([]rune(text)) {
		if unit == '\n' {
			inputs = append(inputs, withModifier(VK_SHIFT, VK_RETURN)...)
			continue
		}
		inputs = append(inputs,
			keyEvent(0, unit, KEYEVENTF_UNICODE),
			keyEvent(0, unit, KEYEVENTF_UNICODE|KEYEVENTF_KEYUP))
	}
	return sendInputs(inputs)
}

func SendCtrl(vk uint16) error {
	return sendInputs(withModifier(VK_CONTROL, vk))
}

func KeyboardLayouts() []uintptr {
	count := int(user("GetKeyboardLayoutList", 0, 0))
	if count == 0 {
		return nil
	}
	layouts := make([]uintptr, count)
	count = int(user("GetKeyboardLayoutList", uintptr(count), uintptr(unsafe.Pointer(&layouts[0]))))
	return layouts[:count]
}

func WindowLayout(hwnd uintptr) uintptr {
	return user("GetKeyboardLayout", windowThread(hwnd))
}

func RequestLayout(hwnd, layout uintptr) {
	if hwnd != 0 {
		PostMessage(hwnd, WM_INPUTLANGCHANGEREQUEST, 0, layout)
	}
}

func localeInfo(langID uint16, infoType uintptr) string {
	var buffer [128]uint16
	length := kernel("GetLocaleInfoW", uintptr(langID), infoType, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if length == 0 {
		return ""
	}
	return syscall.UTF16ToString(buffer[:])
}

func LocaleName(langID uint16) string {
	return localeInfo(langID, LOCALE_SNAME)
}

func LocaleLanguageName(langID uint16) string {
	return localeInfo(langID, LOCALE_SLOCALIZEDDISPLAYNAME)
}

func VKFromScan(scanCode uint32, layout uintptr) uint32 {
	return uint32(user("MapVirtualKeyExW", uintptr(scanCode), MAPVK_VSC_TO_VK_EX, layout))
}

func KeyText(vk uint32, layout uintptr, shift, capsLock, altGr bool) (text string, dead bool) {
	var keyState [256]byte
	if shift {
		keyState[VK_SHIFT] = 0x80
		keyState[VK_LSHIFT] = 0x80
	}
	if capsLock {
		keyState[VK_CAPITAL] = 1
	}
	if altGr {
		keyState[VK_CONTROL] = 0x80
		keyState[VK_MENU] = 0x80
		keyState[VK_LCONTROL] = 0x80
		keyState[VK_RMENU] = 0x80
	}

	scanCode := user("MapVirtualKeyExW", uintptr(vk), MAPVK_VK_TO_VSC, layout)
	var buffer [8]uint16
	length := int32(user("ToUnicodeEx",
		uintptr(vk), scanCode,
		uintptr(unsafe.Pointer(&keyState[0])),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)),
		toUnicodeNoChange, layout))

	if length < 0 {
		return string(utf16.Decode(buffer[:1])), true
	}
	return string(utf16.Decode(buffer[:length])), false
}
