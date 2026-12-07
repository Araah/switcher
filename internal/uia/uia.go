//go:build windows

package uia

import (
	"time"
	"unsafe"

	"lsw/internal/w32"
)

var (
	clsidCUIAutomation = w32.GUID{Data1: 0xFF48DBA4, Data2: 0x60EF, Data3: 0x4201,
		Data4: [8]byte{0xAA, 0x87, 0x54, 0x10, 0x3E, 0xEF, 0x59, 0x4E}}
	iidIUIAutomation = w32.GUID{Data1: 0x30CBE57D, Data2: 0xD9D0, Data3: 0x452A,
		Data4: [8]byte{0xAB, 0x13, 0x7A, 0xC5, 0xAC, 0x48, 0x25, 0xEE}}
)

// номера в vtable, считал по UIAutomationClient.h
const (
	automationGetFocusedElement = 8
	elementCurrentIsPassword    = 35
)

type Result struct {
	Password bool
	OK       bool
}

type Client struct {
	com *w32.COM
}

func Start() (*Client, error) {
	com, err := w32.StartCOM(&clsidCUIAutomation, &iidIUIAutomation)
	if err != nil {
		return nil, err
	}
	return &Client{com: com}, nil
}

func (c *Client) Ask() <-chan Result {
	reply := make(chan Result, 1)
	queued := c.com.Go(func(automation uintptr) {
		reply <- focusedIsPassword(automation)
	})
	if !queued {
		return nil
	}
	return reply
}

func focusedIsPassword(automation uintptr) Result {
	var element uintptr
	hr := w32.VCall(automation, automationGetFocusedElement, uintptr(unsafe.Pointer(&element)))
	if hr < 0 || element == 0 {
		return Result{}
	}
	defer w32.Release(element)

	var isPassword int32
	hr = w32.VCall(element, elementCurrentIsPassword, uintptr(unsafe.Pointer(&isPassword)))
	return Result{Password: isPassword != 0, OK: hr >= 0}
}

func Wait(reply <-chan Result, timeout time.Duration) Result {
	if reply == nil {
		return Result{}
	}
	select {
	case result := <-reply:
		return result
	case <-time.After(timeout):
		return Result{}
	}
}
