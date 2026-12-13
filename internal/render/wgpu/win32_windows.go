package wgpu

import (
	"fmt"
	"syscall"
	"unsafe"

	"visualizer/internal/render"

	"golang.org/x/sys/windows"
)

var (
	user32                        = windows.NewLazySystemDLL("user32.dll")
	kernel32                      = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassExW          = user32.NewProc("RegisterClassExW")
	procCreateWindowExW           = user32.NewProc("CreateWindowExW")
	procDefWindowProcW            = user32.NewProc("DefWindowProcW")
	procDestroyWindow             = user32.NewProc("DestroyWindow")
	procShowWindow                = user32.NewProc("ShowWindow")
	procSetWindowTextW            = user32.NewProc("SetWindowTextW")
	procPeekMessageW              = user32.NewProc("PeekMessageW")
	procTranslateMessage          = user32.NewProc("TranslateMessage")
	procDispatchMessageW          = user32.NewProc("DispatchMessageW")
	procPostQuitMessage           = user32.NewProc("PostQuitMessage")
	procLoadCursorW               = user32.NewProc("LoadCursorW")
	procAdjustWindowRect          = user32.NewProc("AdjustWindowRectEx")
	procSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware        = user32.NewProc("SetProcessDPIAware")
	procGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	procMonitorFromWindow         = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW           = user32.NewProc("GetMonitorInfoW")
	procGetWindowLongPtrW         = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW         = user32.NewProc("SetWindowLongPtrW")
	procGetWindowRect             = user32.NewProc("GetWindowRect")
	procSetWindowPos              = user32.NewProc("SetWindowPos")
	procGetModuleHandleW          = kernel32.NewProc("GetModuleHandleW")
	procQPC                       = kernel32.NewProc("QueryPerformanceCounter")
	procQPF                       = kernel32.NewProc("QueryPerformanceFrequency")
	qpcFreq                       int64
)

func init() {
	// Enable Per-Monitor DPI Awareness v2 so Windows DWM never bilinearly stretches the swapchain.
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
	const dpiContextPerMonitorAwareV2 = ^uintptr(3)
	ret, _, _ := procSetProcessDpiAwarenessCtx.Call(dpiContextPerMonitorAwareV2)
	if ret == 0 {
		_, _, _ = procSetProcessDPIAware.Call()
	}

	procQPF.Call(uintptr(unsafe.Pointer(&qpcFreq)))
	if qpcFreq <= 0 {
		qpcFreq = 10000000
	}
}

func primaryScreenSize() (int, int) {
	w, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	h, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	return int(w), int(h)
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
	wsOverlappedWindow   = 0x00CF0000
	wsPopup              = 0x80000000
	wsVisible            = 0x10000000
	cwUseDefault         = 0x80000000
	swShow               = 5
	pmRemove             = 0x0001
	gwlStyle             = ^uintptr(15) // -16
	monitorDefaultToNear = 2
	swpFrameChanged      = 0x0020
	swpNoZOrder          = 0x0004
	swpNoOwnerZOrder     = 0x0200
	wmDestroy            = 0x0002
	wmSize             = 0x0005
	wmEraseBkgnd       = 0x0014
	wmClose            = 0x0010
	wmQuit             = 0x0012
	wmKeyDown          = 0x0100
	vkEscape           = 0x1B
	vkSpace            = 0x20
	vkLeft             = 0x25
	vkRight            = 0x27
	vkA                = 0x41
	vkB                = 0x42
	vkC                = 0x43
	vkK                = 0x4B
	vkL                = 0x4C
	vkM                = 0x4D
	vkP                = 0x50
	vkW                = 0x57
	vkX                = 0x58
	vkF3               = 0x72
	vkF11              = 0x7A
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

var (
	classRegistered bool
	pendingInput    render.InputEvents
)

func wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmClose:
		pendingInput.Quit = true
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		pendingInput.Quit = true
		procPostQuitMessage.Call(0)
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		w := int(lParam & 0xFFFF)
		h := int((lParam >> 16) & 0xFFFF)
		if w > 0 && h > 0 {
			pendingInput.ResizeW = w
			pendingInput.ResizeH = h
		}
		return 0
	case wmKeyDown:
		// Ignore auto-repeat (bit 30 of lParam)
		if (lParam & (1 << 30)) == 0 {
			switch wParam {
			case vkEscape:
				pendingInput.Quit = true
				procPostQuitMessage.Call(0)
				return 0
			case vkF11:
				pendingInput.ToggleFullscr = true
			case vkF3:
				pendingInput.ToggleHUD = true
			case vkSpace, vkRight:
				pendingInput.NextArtwork = true
			case vkLeft:
				pendingInput.PrevArtwork = true
			case vkP:
				pendingInput.TogglePause = true
			case vkL:
				pendingInput.LoveWorld = true
			case vkW:
				pendingInput.WrongVibe = true
			case vkK:
				pendingInput.SkipScene = true
			case vkB:
				pendingInput.ToggleBlackout = true
			case vkX:
				pendingInput.ToggleStrobeKill = true
			case vkA:
				pendingInput.PinAlbum = true
			case vkM:
				pendingInput.ToggleBoxMode = true
			case vkC:
				pendingInput.ToggleCalibrate = true
			}
		}
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

type monitorInfo struct {
	cbSize    uint32
	rcMonitor rect
	rcWork    rect
	dwFlags   uint32
}

type win32Window struct {
	hinstance  uintptr
	hwnd       uintptr
	msg        winMsg
	fullscreen bool
	savedStyle uintptr
	savedRect  rect
}

func createWin32Window(title string, width, height int) (*win32Window, error) {
	hinst, _, _ := procGetModuleHandleW.Call(0)
	className, err := syscall.UTF16PtrFromString("ColossusWebGPUWndClass")
	if err != nil {
		return nil, err
	}
	windowTitle, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return nil, err
	}

	if !classRegistered {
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
		classRegistered = true
	}

	pendingInput = render.InputEvents{}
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

func (w *win32Window) pollInput() render.InputEvents {
	if w == nil {
		ev := pendingInput
		pendingInput = render.InputEvents{}
		return ev
	}
	for {
		ret, _, _ := procPeekMessageW.Call(
			uintptr(unsafe.Pointer(&w.msg)),
			0, 0, 0, pmRemove,
		)
		if ret == 0 {
			break
		}
		if w.msg.message == wmQuit {
			pendingInput.Quit = true
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&w.msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&w.msg)))
	}
	ev := pendingInput
	pendingInput = render.InputEvents{Quit: ev.Quit}
	if ev.ToggleFullscr {
		w.toggleFullscreen()
		// Drain any WM_SIZE generated synchronously by SetWindowPos
		for {
			ret, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&w.msg)), 0, 0, 0, pmRemove)
			if ret == 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&w.msg)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&w.msg)))
		}
		if pendingInput.ResizeW > 0 && pendingInput.ResizeH > 0 {
			ev.ResizeW = pendingInput.ResizeW
			ev.ResizeH = pendingInput.ResizeH
			pendingInput.ResizeW = 0
			pendingInput.ResizeH = 0
		}
	}
	return ev
}

func (w *win32Window) toggleFullscreen() {
	if w == nil || w.hwnd == 0 {
		return
	}
	if !w.fullscreen {
		w.savedStyle, _, _ = procGetWindowLongPtrW.Call(w.hwnd, gwlStyle)
		procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&w.savedRect)))
		hMon, _, _ := procMonitorFromWindow.Call(w.hwnd, monitorDefaultToNear)
		mi := monitorInfo{cbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
		ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
		if ok == 0 {
			return
		}
		procSetWindowLongPtrW.Call(w.hwnd, gwlStyle, (w.savedStyle&^wsOverlappedWindow)|wsPopup|wsVisible)
		procSetWindowPos.Call(
			w.hwnd, 0,
			uintptr(mi.rcMonitor.left), uintptr(mi.rcMonitor.top),
			uintptr(mi.rcMonitor.right-mi.rcMonitor.left), uintptr(mi.rcMonitor.bottom-mi.rcMonitor.top),
			swpNoZOrder|swpNoOwnerZOrder|swpFrameChanged,
		)
		w.fullscreen = true
	} else {
		procSetWindowLongPtrW.Call(w.hwnd, gwlStyle, w.savedStyle)
		procSetWindowPos.Call(
			w.hwnd, 0,
			uintptr(w.savedRect.left), uintptr(w.savedRect.top),
			uintptr(w.savedRect.right-w.savedRect.left), uintptr(w.savedRect.bottom-w.savedRect.top),
			swpNoZOrder|swpNoOwnerZOrder|swpFrameChanged,
		)
		w.fullscreen = false
	}
}

func (w *win32Window) setTitle(title string) {
	if w == nil || w.hwnd == 0 {
		return
	}
	ptr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	procSetWindowTextW.Call(w.hwnd, uintptr(unsafe.Pointer(ptr)))
}

func (w *win32Window) destroy() {
	if w != nil && w.hwnd != 0 {
		procDestroyWindow.Call(w.hwnd)
		w.hwnd = 0
	}
}
