//go:build windows

package w32

import (
	"math"
	"unicode/utf16"
	"unsafe"
)

const (
	NIM_ADD    = 0
	NIM_MODIFY = 1
	NIM_DELETE = 2

	NIF_MESSAGE = 0x01
	NIF_ICON    = 0x02
	NIF_TIP     = 0x04
	NIF_INFO    = 0x10

	NIIF_INFO    = 1
	NIIF_WARNING = 2

	SM_CXSMICON         = 49
	DIB_RGB_COLORS      = 0
	FW_BOLD             = 700
	DEFAULT_CHARSET     = 1
	ANTIALIASED_QUALITY = 4
	TRANSPARENT         = 1

	DT_CENTER     = 0x0001
	DT_VCENTER    = 0x0004
	DT_SINGLELINE = 0x0020
	DT_NOPREFIX   = 0x0800

	MF_STRING    = 0x0000
	MF_GRAYED    = 0x0001
	MF_CHECKED   = 0x0008
	MF_SEPARATOR = 0x0800

	TPM_RIGHTBUTTON = 0x0002
	TPM_RETURNCMD   = 0x0100
)

const badgeFont = "Segoe UI"

type notifyIconData struct {
	Size            uint32
	Window          uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GUID            GUID
	BalloonIcon     uintptr
}

type bitmapInfoHeader struct {
	Size            uint32
	Width           int32
	Height          int32
	Planes          uint16
	BitCount        uint16
	Compression     uint32
	SizeImage       uint32
	XPelsPerMeter   int32
	YPelsPerMeter   int32
	ColorsUsed      uint32
	ColorsImportant uint32
}

type iconInfo struct {
	IsIcon   int32
	HotspotX uint32
	HotspotY uint32
	Mask     uintptr
	Color    uintptr
}

type point struct {
	X int32
	Y int32
}

type Tray struct {
	hwnd    uintptr
	message uint32
	icon    uintptr
	added   bool
}

func NewTray(hwnd uintptr, message uint32) *Tray {
	return &Tray{hwnd: hwnd, message: message}
}

func copyUTF16(destination []uint16, text string) {
	copy(destination[:len(destination)-1], utf16.Encode([]rune(text)))
}

func (t *Tray) shellNotify(operation uintptr, data *notifyIconData) bool {
	data.Size = uint32(unsafe.Sizeof(*data))
	data.Window = t.hwnd
	data.ID = 1
	result, _ := callDLL(shell32, "Shell_NotifyIconW", operation, uintptr(unsafe.Pointer(data)))
	return result != 0
}

func (t *Tray) Set(label string, color uint32, tip string) {
	data := notifyIconData{
		Flags:           NIF_MESSAGE | NIF_ICON | NIF_TIP,
		CallbackMessage: t.message,
		Icon:            badgeIcon(label, color),
	}
	copyUTF16(data.Tip[:], tip)

	if t.added {
		t.shellNotify(NIM_MODIFY, &data)
	} else {
		t.added = t.shellNotify(NIM_ADD, &data)
	}

	user("DestroyIcon", t.icon)
	t.icon = data.Icon
}

func (t *Tray) Notify(title, text string, warning bool) {
	data := notifyIconData{Flags: NIF_INFO, InfoFlags: NIIF_INFO}
	if warning {
		data.InfoFlags = NIIF_WARNING
	}
	copyUTF16(data.InfoTitle[:], title)
	copyUTF16(data.Info[:], text)
	t.shellNotify(NIM_MODIFY, &data)
}

func (t *Tray) Reset() {
	t.added = false
}

func (t *Tray) Remove() {
	if t.added {
		t.shellNotify(NIM_DELETE, &notifyIconData{})
		t.added = false
	}
	user("DestroyIcon", t.icon)
	t.icon = 0
}

func badgeIcon(text string, color uint32) uintptr {
	size := max(int(user("GetSystemMetrics", SM_CXSMICON)), 16)

	header := bitmapInfoHeader{Width: int32(size), Height: -int32(size), Planes: 1, BitCount: 32}
	header.Size = uint32(unsafe.Sizeof(header))

	hdc := gdi("CreateCompatibleDC", 0)
	defer gdi("DeleteDC", hdc)

	var bits uintptr
	bitmap := gdi("CreateDIBSection", hdc, uintptr(unsafe.Pointer(&header)), DIB_RGB_COLORS,
		uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 {
		return 0
	}
	defer gdi("DeleteObject", bitmap)

	drawBadgeText(hdc, bitmap, text, size)
	pixels := unsafe.Slice((*byte)(unsafe.Pointer(bits)), size*size*4)
	paintBadge(pixels, size, color)

	mask := gdi("CreateBitmap", uintptr(size), uintptr(size), 1, 1, 0)
	defer gdi("DeleteObject", mask)

	info := iconInfo{IsIcon: 1, Mask: mask, Color: bitmap}
	return user("CreateIconIndirect", uintptr(unsafe.Pointer(&info)))
}

func drawBadgeText(hdc, bitmap uintptr, text string, size int) {
	fontHeight := -int32(float64(size) * 0.62)
	font := gdi("CreateFontW", uintptr(fontHeight), 0, 0, 0, FW_BOLD, 0, 0, 0,
		DEFAULT_CHARSET, 0, 0, ANTIALIASED_QUALITY, 0, uintptr(unsafe.Pointer(U16(badgeFont))))
	defer gdi("DeleteObject", font)

	oldBitmap := gdi("SelectObject", hdc, bitmap)
	oldFont := gdi("SelectObject", hdc, font)
	gdi("SetBkMode", hdc, TRANSPARENT)
	gdi("SetTextColor", hdc, 0xFFFFFF)

	bounds := [4]int32{0, 0, int32(size), int32(size)}
	user("DrawTextW", hdc, uintptr(unsafe.Pointer(U16(text))), ^uintptr(0),
		uintptr(unsafe.Pointer(&bounds)), DT_CENTER|DT_VCENTER|DT_SINGLELINE|DT_NOPREFIX)
	gdi("GdiFlush")

	gdi("SelectObject", hdc, oldFont)
	gdi("SelectObject", hdc, oldBitmap)
}

func paintBadge(pixels []byte, size int, color uint32) {
	background := [3]float64{
		float64(color&0xFF) / 255,
		float64(color>>8&0xFF) / 255,
		float64(color>>16&0xFF) / 255,
	}
	radius := float64(size) * 0.22

	for y := range size {
		for x := range size {
			pixel := pixels[(y*size+x)*4:][:4]
			textCoverage := float64(max(pixel[0], pixel[1], pixel[2])) / 255
			for channel := range 3 {
				value := textCoverage + background[channel]*(1-textCoverage)
				pixel[channel] = byte(value*255 + 0.5)
			}
			alpha := cornerAlpha(float64(x)+0.5, float64(y)+0.5, float64(size), radius)
			pixel[3] = byte(alpha*255 + 0.5)
		}
	}
}

func cornerAlpha(x, y, size, radius float64) float64 {
	outsideX := max(radius-x, x-(size-radius), 0)
	outsideY := max(radius-y, y-(size-radius), 0)
	if outsideX == 0 || outsideY == 0 {
		return 1
	}
	distance := math.Hypot(outsideX, outsideY)
	return math.Max(0, math.Min(1, radius-distance+0.5))
}

type Menu uintptr

func NewMenu() Menu {
	return Menu(user("CreatePopupMenu"))
}

func (m Menu) Add(id int, text string, checked bool) {
	flags := uintptr(MF_STRING)
	if checked {
		flags |= MF_CHECKED
	}
	user("AppendMenuW", uintptr(m), flags, uintptr(id), uintptr(unsafe.Pointer(U16(text))))
}

func (m Menu) Label(text string) {
	user("AppendMenuW", uintptr(m), MF_STRING|MF_GRAYED, 0, uintptr(unsafe.Pointer(U16(text))))
}

func (m Menu) Separator() {
	user("AppendMenuW", uintptr(m), MF_SEPARATOR, 0, 0)
}

func (m Menu) Show(owner uintptr) int {
	defer user("DestroyMenu", uintptr(m))

	var cursor point
	user("GetCursorPos", uintptr(unsafe.Pointer(&cursor)))
	user("SetForegroundWindow", owner)
	selected := user("TrackPopupMenu", uintptr(m), TPM_RETURNCMD|TPM_RIGHTBUTTON,
		uintptr(cursor.X), uintptr(cursor.Y), 0, owner, 0)
	PostMessage(owner, WM_NULL, 0, 0) // без этого меню трея не закрывается по клику мимо
	return int(selected)
}
