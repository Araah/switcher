//go:build windows

package w32

import (
	"errors"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	procsMutex sync.Mutex
	procs      = map[string]*syscall.LazyProc{}
)

//go:uintptrescapes
func callDLL(dll *syscall.LazyDLL, name string, args ...uintptr) (uintptr, error) {
	key := dll.Name + "!" + name
	procsMutex.Lock()
	proc := procs[key]
	if proc == nil {
		proc = dll.NewProc(name)
		procs[key] = proc
	}
	procsMutex.Unlock()

	result, _, err := proc.Call(args...)
	return result, err
}

//go:uintptrescapes
func user(name string, args ...uintptr) uintptr {
	result, _ := callDLL(user32, name, args...)
	return result
}

//go:uintptrescapes
func kernel(name string, args ...uintptr) uintptr {
	result, _ := callDLL(kernel32, name, args...)
	return result
}

//go:uintptrescapes
func gdi(name string, args ...uintptr) uintptr {
	result, _ := callDLL(gdi32, name, args...)
	return result
}

//go:uintptrescapes
func advapi(name string, args ...uintptr) uintptr {
	result, _ := callDLL(advapi32, name, args...)
	return result
}

//go:uintptrescapes
func userWithError(name string, args ...uintptr) (uintptr, error) {
	result, err := callDLL(user32, name, args...)
	if result != 0 {
		return result, nil
	}
	if errno, ok := err.(syscall.Errno); ok && errno != 0 {
		return 0, errno
	}
	return 0, errors.New(name + " failed")
}

func U16(text string) *uint16 {
	pointer, _ := syscall.UTF16PtrFromString(text)
	return pointer
}

const (
	WM_NULL        = 0x0000
	WM_DESTROY     = 0x0002
	WM_KEYDOWN     = 0x0100
	WM_KEYUP       = 0x0101
	WM_SYSKEYDOWN  = 0x0104
	WM_SYSKEYUP    = 0x0105
	WM_TIMER       = 0x0113
	WM_CONTEXTMENU = 0x007B
	WM_LBUTTONDOWN = 0x0201
	WM_LBUTTONUP   = 0x0202
	WM_RBUTTONDOWN = 0x0204
	WM_RBUTTONUP   = 0x0205
	WM_MBUTTONDOWN = 0x0207
	WM_XBUTTONDOWN = 0x020B
	WM_APP         = 0x8000

	WH_KEYBOARD_LL = 13
	WH_MOUSE_LL    = 14
	LLKHF_EXTENDED = 0x01
	LLKHF_INJECTED = 0x10

	WM_INPUTLANGCHANGEREQUEST = 0x0050

	WS_POPUP                          = 0x80000000
	MB_ICONINFORMATION                = 0x40
	PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
	GWL_STYLE                         = -16
	ES_PASSWORD                       = 0x0020
	ERROR_ALREADY_EXISTS              = 183
)

type KBDLLHOOKSTRUCT struct {
	VkCode    uint32
	ScanCode  uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type windowClass struct {
	Size        uint32
	Style       uint32
	WndProc     uintptr
	ClassExtra  int32
	WindowExtra int32
	Instance    uintptr
	Icon        uintptr
	Cursor      uintptr
	Background  uintptr
	MenuName    *uint16
	ClassName   *uint16
	SmallIcon   uintptr
}

type message struct {
	Window  uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	X       int32
	Y       int32
	Private uint32
}

type guiThreadInfo struct {
	Size        uint32
	Flags       uint32
	Active      uintptr
	Focus       uintptr
	Capture     uintptr
	MenuOwner   uintptr
	MoveSize    uintptr
	Caret       uintptr
	CaretBounds [4]int32
}

func moduleHandle() uintptr {
	return kernel("GetModuleHandleW", 0)
}

func CreateWindow(className string, windowProc uintptr) (uintptr, error) {
	class := windowClass{
		WndProc:   windowProc,
		Instance:  moduleHandle(),
		ClassName: U16(className),
	}
	class.Size = uint32(unsafe.Sizeof(class))
	if _, err := userWithError("RegisterClassExW", uintptr(unsafe.Pointer(&class))); err != nil {
		return 0, err
	}
	return userWithError("CreateWindowExW",
		0, uintptr(unsafe.Pointer(U16(className))), uintptr(unsafe.Pointer(U16(className))), WS_POPUP,
		0, 0, 0, 0, 0, 0, moduleHandle(), 0)
}

func DestroyWindow(hwnd uintptr) {
	user("DestroyWindow", hwnd)
}

func DefWindowProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	return user("DefWindowProcW", hwnd, uintptr(msg), wParam, lParam)
}

func RunLoop() {
	var msg message
	for int32(user("GetMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0)) > 0 {
		user("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
		user("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
	}
}

func PostMessage(hwnd uintptr, msg uint32, wParam, lParam uintptr) bool {
	return user("PostMessageW", hwnd, uintptr(msg), wParam, lParam) != 0
}

func PostQuitMessage() {
	user("PostQuitMessage", 0)
}

func SetTimer(hwnd, timerID uintptr, intervalMs uint32) {
	user("SetTimer", hwnd, timerID, uintptr(intervalMs), 0)
}

func RegisterWindowMessage(name string) uint32 {
	return uint32(user("RegisterWindowMessageW", uintptr(unsafe.Pointer(U16(name)))))
}

func MessageBox(text, title string) {
	user("MessageBoxW", 0,
		uintptr(unsafe.Pointer(U16(text))), uintptr(unsafe.Pointer(U16(title))), MB_ICONINFORMATION)
}

func SetHook(hookType int32, callback uintptr) (uintptr, error) {
	return userWithError("SetWindowsHookExW", uintptr(hookType), callback, moduleHandle(), 0)
}

func Unhook(hook uintptr) {
	user("UnhookWindowsHookEx", hook)
}

func CallNextHook(code, wParam, lParam uintptr) uintptr {
	return user("CallNextHookEx", 0, code, wParam, lParam)
}

func GetForegroundWindow() uintptr {
	return user("GetForegroundWindow")
}

func windowThread(hwnd uintptr) uintptr {
	return user("GetWindowThreadProcessId", hwnd, 0)
}

func WindowPID(hwnd uintptr) uint32 {
	var pid uint32
	user("GetWindowThreadProcessId", hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func ProcessName(pid uint32) string {
	process := kernel("OpenProcess", PROCESS_QUERY_LIMITED_INFORMATION, 0, uintptr(pid))
	if process == 0 {
		return ""
	}
	defer kernel("CloseHandle", process)

	buffer := make([]uint16, 1024)
	length := uint32(len(buffer))
	ok := kernel("QueryFullProcessImageNameW", process, 0,
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&length)))
	if ok == 0 {
		return ""
	}

	path := syscall.UTF16ToString(buffer[:length])
	fileName := path[strings.LastIndexAny(path, `\/`)+1:]
	return strings.ToLower(fileName)
}

func FocusWindow() (foreground, focus uintptr) {
	foreground = GetForegroundWindow()
	if foreground == 0 {
		return 0, 0
	}

	info := guiThreadInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	found := user("GetGUIThreadInfo", windowThread(foreground), uintptr(unsafe.Pointer(&info)))
	if found != 0 && info.Focus != 0 {
		return foreground, info.Focus
	}
	return foreground, foreground
}

func ClassName(hwnd uintptr) string {
	var buffer [64]uint16
	length := user("GetClassNameW", hwnd, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	return syscall.UTF16ToString(buffer[:length])
}

func isEditClass(className string) bool {
	upper := strings.ToUpper(className)
	switch {
	case className == "Edit":
		return true
	case strings.HasSuffix(upper, ".EDIT"), strings.Contains(upper, ".EDIT."):
		return true
	}
	return false
}

func IsWin32Password(hwnd uintptr) bool {
	if hwnd == 0 || !isEditClass(ClassName(hwnd)) {
		return false
	}
	styleIndex := int64(GWL_STYLE)
	style := user("GetWindowLongPtrW", hwnd, uintptr(styleIndex))
	return style&ES_PASSWORD != 0
}

func ExePath() string {
	var buffer [1024]uint16
	length := kernel("GetModuleFileNameW", 0, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	return syscall.UTF16ToString(buffer[:length])
}
