package main

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procShowWindow       = user32.NewProc("ShowWindow")
	procPeekMessageW     = user32.NewProc("PeekMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procLoadCursorW      = user32.NewProc("LoadCursorW")
	procAdjustWindowRect = user32.NewProc("AdjustWindowRectEx")
	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procQPC              = kernel32.NewProc("QueryPerformanceCounter")
	procQPF              = kernel32.NewProc("QueryPerformanceFrequency")
	qpcFreq              int64
)

func init() {
	procQPF.Call(uintptr(unsafe.Pointer(&qpcFreq)))
	if qpcFreq <= 0 {
		qpcFreq = 10000000
	}
}

func qpcNow() int64 {
	var c int64
	procQPC.Call(uintptr(unsafe.Pointer(&c)))
	return c
}

func qpcSinceMs(start int64) float64 {
	return float64(qpcNow()-start) * 1000.0 / float64(qpcFreq)
}

const (
	wsOverlappedWindow = 0x00CF0000
	wsVisible          = 0x10000000
	cwUseDefault       = 0x80000000
	swShow             = 5
	pmRemove           = 0x0001
	wmDestroy          = 0x0002
	wmClose            = 0x0010
	wmQuit             = 0x0012
	wmKeyDown          = 0x0100
	vkEscape           = 0x1B
	idcArrow           = 32512
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x, y int32
}

type rect struct {
	left, top, right, bottom int32
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

var windowClosed bool

func wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		windowClosed = true
		procPostQuitMessage.Call(0)
		return 0
	case wmKeyDown:
		if wParam == vkEscape {
			windowClosed = true
			procPostQuitMessage.Call(0)
			return 0
		}
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

type win32Window struct {
	hinstance uintptr
	hwnd      uintptr
	msg       winMsg
}

func createWin32Window(title string, width, height int) (*win32Window, error) {
	hinst, _, _ := procGetModuleHandleW.Call(0)
	className, err := syscall.UTF16PtrFromString("ColossusSpikeWndClass")
	if err != nil {
		return nil, err
	}
	windowTitle, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return nil, err
	}

	cursor, _, _ := procLoadCursorW.Call(0, uintptr(idcArrow))
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     hinst,
		hCursor:       cursor,
		lpszClassName: className,
	}
	atom, _, errReg := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return nil, fmt.Errorf("RegisterClassExW: %v", errReg)
	}

	r := rect{left: 0, top: 0, right: int32(width), bottom: int32(height)}
	procAdjustWindowRect.Call(uintptr(unsafe.Pointer(&r)), wsOverlappedWindow, 0, 0)
	winW := uintptr(r.right - r.left)
	winH := uintptr(r.bottom - r.top)

	hwnd, _, errCreate := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowTitle)),
		wsOverlappedWindow|wsVisible,
		cwUseDefault, cwUseDefault,
		winW, winH,
		0, 0, hinst, 0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowExW: %v", errCreate)
	}
	procShowWindow.Call(hwnd, swShow)
	return &win32Window{hinstance: hinst, hwnd: hwnd}, nil
}

func (w *win32Window) pollEvents() bool {
	for {
		ret, _, _ := procPeekMessageW.Call(
			uintptr(unsafe.Pointer(&w.msg)),
			0, 0, 0, pmRemove,
		)
		if ret == 0 {
			break
		}
		if w.msg.message == wmQuit {
			return false
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&w.msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&w.msg)))
	}
	return !windowClosed
}

func (w *win32Window) destroy() {
	if w != nil && w.hwnd != 0 {
		procDestroyWindow.Call(w.hwnd)
		w.hwnd = 0
	}
}
