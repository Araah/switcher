//go:build windows

package w32

import (
	"errors"
	"runtime"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	CF_BITMAP          = 2
	CF_METAFILEPICT    = 3
	CF_PALETTE         = 9
	CF_UNICODETEXT     = 13
	CF_ENHMETAFILE     = 14
	CF_OWNERDISPLAY    = 0x80
	CF_DSPBITMAP       = 0x82
	CF_DSPMETAFILEPICT = 0x83
	CF_DSPENHMETAFILE  = 0x8E
	GMEM_MOVEABLE      = 0x0002
)

var gdiClipboardFormats = map[uintptr]bool{
	CF_BITMAP: true, CF_METAFILEPICT: true, CF_PALETTE: true, CF_ENHMETAFILE: true,
	CF_OWNERDISPLAY: true, CF_DSPBITMAP: true, CF_DSPMETAFILEPICT: true, CF_DSPENHMETAFILE: true,
}

var privacyClipboardFormats = []string{
	"ExcludeClipboardContentFromMonitorProcessing",
	"CanIncludeInClipboardHistory",
	"CanUploadToCloudClipboard",
}

type clipboardItem struct {
	format uint32
	data   []byte
}

type Clipboard []clipboardItem

func withClipboard(owner uintptr, action func()) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	for range 25 {
		if user("OpenClipboard", owner) != 0 {
			defer user("CloseClipboard")
			action()
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("clipboard is busy")
}

func globalBytes(handle uintptr) []byte {
	size := kernel("GlobalSize", handle)
	pointer := kernel("GlobalLock", handle)
	if pointer == 0 {
		return nil
	}
	defer kernel("GlobalUnlock", handle)
	return append([]byte{}, unsafe.Slice((*byte)(unsafe.Pointer(pointer)), size)...)
}

func setClipboardBytes(format uint32, data []byte) bool {
	handle := kernel("GlobalAlloc", GMEM_MOVEABLE, uintptr(max(len(data), 1)))
	if handle == 0 {
		return false
	}
	if pointer := kernel("GlobalLock", handle); pointer != 0 {
		copy(unsafe.Slice((*byte)(unsafe.Pointer(pointer)), len(data)), data)
		kernel("GlobalUnlock", handle)
	}
	if user("SetClipboardData", uintptr(format), handle) == 0 {
		kernel("GlobalFree", handle)
		return false
	}
	return true
}

func metafileBytes(handle uintptr) []byte {
	size := gdi("GetEnhMetaFileBits", handle, 0, 0)
	if size == 0 {
		return nil
	}
	data := make([]byte, size)
	if gdi("GetEnhMetaFileBits", handle, size, uintptr(unsafe.Pointer(&data[0]))) == 0 {
		return nil
	}
	return data
}

func setClipboardMetafile(format uint32, data []byte) bool {
	metafile := gdi("SetEnhMetaFileBits", uintptr(len(data)), uintptr(unsafe.Pointer(&data[0])))
	if metafile == 0 {
		return false
	}
	if user("SetClipboardData", uintptr(format), metafile) == 0 {
		gdi("DeleteEnhMetaFile", metafile)
		return false
	}
	return true
}

func SaveClipboard(owner uintptr) (Clipboard, error) {
	var saved Clipboard
	formats := 0
	err := withClipboard(owner, func() {
		format := user("EnumClipboardFormats", 0)
		for ; format != 0; format = user("EnumClipboardFormats", format) {
			formats++
			var data []byte
			switch {
			case format == CF_ENHMETAFILE: // картинки из Word и Excel, WMF Windows сделает из него сама
				data = metafileBytes(user("GetClipboardData", format))
			case !gdiClipboardFormats[format]:
				data = globalBytes(user("GetClipboardData", format))
			}
			if data != nil {
				saved = append(saved, clipboardItem{uint32(format), data})
			}
		}
	})
	if err == nil && formats > 0 && len(saved) == 0 {
		err = errors.New("clipboard data can't be saved")
	}
	return saved, err
}

func RestoreClipboard(owner uintptr, saved Clipboard) error {
	failed := false
	err := withClipboard(owner, func() {
		user("EmptyClipboard")
		if len(saved) == 0 {
			return
		}
		restored := map[uint32]bool{}
		for _, item := range saved {
			restored[item.format] = true
			set := setClipboardBytes
			if item.format == CF_ENHMETAFILE {
				set = setClipboardMetafile
			}
			if !set(item.format, item.data) {
				failed = true
			}
		}
		for _, name := range privacyClipboardFormats {
			format := uint32(user("RegisterClipboardFormatW", uintptr(unsafe.Pointer(U16(name)))))
			if format != 0 && !restored[format] {
				setClipboardBytes(format, []byte{0, 0, 0, 0})
			}
		}
	})
	if err == nil && failed {
		err = errors.New("some clipboard formats were not restored")
	}
	return err
}

func ClipboardText(owner uintptr) string {
	var text string
	withClipboard(owner, func() {
		data := globalBytes(user("GetClipboardData", CF_UNICODETEXT))
		units := make([]uint16, 0, len(data)/2)
		for i := 0; i+1 < len(data); i += 2 {
			unit := uint16(data[i]) | uint16(data[i+1])<<8
			if unit == 0 {
				break
			}
			units = append(units, unit)
		}
		text = string(utf16.Decode(units))
	})
	return text
}

func ClearClipboard(owner uintptr) {
	withClipboard(owner, func() {
		user("EmptyClipboard")
	})
}

func ClipboardSequence() uint32 {
	return uint32(user("GetClipboardSequenceNumber"))
}
