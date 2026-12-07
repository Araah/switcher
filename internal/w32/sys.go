//go:build windows

package w32

import (
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

type GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

const (
	CLSCTX_ALL        = 0x17
	SW_SHOWNORMAL     = 1
	HKEY_CURRENT_USER = 0x80000001
	KEY_QUERY_VALUE   = 0x0001
	KEY_SET_VALUE     = 0x0002
	REG_SZ            = 1
)

func hresultError(hr uintptr) error {
	if int32(hr) < 0 {
		return syscall.Errno(uint32(hr))
	}
	return nil
}

func CoInitMTA() error {
	hr, _ := callDLL(ole32, "CoInitializeEx", 0, 0)
	return hresultError(hr)
}

func CoCreateInstance(clsid, iid *GUID) (uintptr, error) {
	var object uintptr
	hr, _ := callDLL(ole32, "CoCreateInstance",
		uintptr(unsafe.Pointer(clsid)), 0, CLSCTX_ALL,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&object)))
	return object, hresultError(hr)
}

//go:uintptrescapes
func VCall(object uintptr, methodIndex int, args ...uintptr) int32 {
	vtable := *(*uintptr)(unsafe.Pointer(object))
	method := *(*uintptr)(unsafe.Pointer(vtable + uintptr(methodIndex)*unsafe.Sizeof(vtable)))
	result, _, _ := syscall.SyscallN(method, append([]uintptr{object}, args...)...)
	return int32(result)
}

func Release(object uintptr) {
	VCall(object, 2) // IUnknown::Release
}

type COM struct {
	jobs      chan func(object uintptr)
	busySince atomic.Int64
}

func StartCOM(clsid, iid *GUID) (*COM, error) {
	com := &COM{jobs: make(chan func(uintptr), 16)}
	ready := make(chan error)
	go com.worker(clsid, iid, ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return com, nil
}

func (c *COM) worker(clsid, iid *GUID, ready chan<- error) {
	runtime.LockOSThread()
	if err := CoInitMTA(); err != nil {
		ready <- err
		return
	}
	object, err := CoCreateInstance(clsid, iid)
	ready <- err
	if err != nil {
		return
	}
	for job := range c.jobs {
		c.busySince.Store(time.Now().UnixNano())
		job(object)
		c.busySince.Store(0)
	}
}

func (c *COM) Go(job func(object uintptr)) bool {
	// чужой процесс завис на вызове UIA: не ставим в очередь, а сразу отказываем
	if since := c.busySince.Load(); since != 0 && time.Since(time.Unix(0, since)) > time.Second {
		return false
	}
	select {
	case c.jobs <- job:
		return true
	default:
		return false
	}
}

func SingleInstance(name string) (mutex uintptr, first bool) {
	mutex, err := callDLL(kernel32, "CreateMutexW", 0, 0, uintptr(unsafe.Pointer(U16(name))))
	return mutex, err != syscall.Errno(ERROR_ALREADY_EXISTS)
}

func CloseHandle(handle uintptr) {
	if handle != 0 {
		kernel("CloseHandle", handle)
	}
}

func ShellOpen(program, path string) {
	callDLL(shell32, "ShellExecuteW", 0,
		uintptr(unsafe.Pointer(U16("open"))),
		uintptr(unsafe.Pointer(U16(program))),
		uintptr(unsafe.Pointer(U16(`"`+path+`"`))),
		0, SW_SHOWNORMAL)
}

func openUserKey(path string, access uintptr) (uintptr, bool) {
	var key uintptr
	status := advapi("RegOpenKeyExW", HKEY_CURRENT_USER,
		uintptr(unsafe.Pointer(U16(path))), 0, access, uintptr(unsafe.Pointer(&key)))
	return key, status == 0
}

func RegGetString(path, name string) (string, bool) {
	key, ok := openUserKey(path, KEY_QUERY_VALUE)
	if !ok {
		return "", false
	}
	defer advapi("RegCloseKey", key)

	var buffer [1024]uint16
	var valueType uint32
	size := uint32(len(buffer)*2 - 2)
	status := advapi("RegQueryValueExW", key, uintptr(unsafe.Pointer(U16(name))), 0,
		uintptr(unsafe.Pointer(&valueType)),
		uintptr(unsafe.Pointer(&buffer[0])),
		uintptr(unsafe.Pointer(&size)))
	if status != 0 || valueType != REG_SZ {
		return "", false
	}
	return syscall.UTF16ToString(buffer[:]), true
}

func RegSetString(path, name, value string) bool {
	key, ok := openUserKey(path, KEY_SET_VALUE)
	if !ok {
		return false
	}
	defer advapi("RegCloseKey", key)

	data, _ := syscall.UTF16FromString(value)
	status := advapi("RegSetValueExW", key, uintptr(unsafe.Pointer(U16(name))), 0, REG_SZ,
		uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
	return status == 0
}

func RegDelete(path, name string) bool {
	key, ok := openUserKey(path, KEY_SET_VALUE)
	if !ok {
		return false
	}
	defer advapi("RegCloseKey", key)
	return advapi("RegDeleteValueW", key, uintptr(unsafe.Pointer(U16(name)))) == 0
}

func CoTaskMemFree(pointer uintptr) {
	callDLL(ole32, "CoTaskMemFree", pointer)
}

func StringAt(pointer uintptr) string {
	if pointer == 0 {
		return ""
	}
	var units []uint16
	for address := pointer; ; address += 2 {
		unit := *(*uint16)(unsafe.Pointer(address))
		if unit == 0 {
			break
		}
		units = append(units, unit)
	}
	return string(utf16.Decode(units))
}
