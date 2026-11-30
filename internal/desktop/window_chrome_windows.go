//go:build windows && !nogui

package desktop

import (
	"log"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

const (
	winGWLStyle      = -16
	winWSPopup       = 0x80000000
	winWSCaption     = 0x00C00000
	winWSSysMenu     = 0x00080000
	winWSThickFrame  = 0x00040000
	winWSMinimizeBox = 0x00020000
	winWSMaximizeBox = 0x00010000

	winRequiredMainFrameStyle = winWSCaption | winWSSysMenu | winWSThickFrame | winWSMinimizeBox | winWSMaximizeBox

	winSWPNoSize       = 0x0001
	winSWPNoMove       = 0x0002
	winSWPNoZOrder     = 0x0004
	winSWPNoActivate   = 0x0010
	winSWPFrameChanged = 0x0020
)

var (
	modUser32               = windows.NewLazySystemDLL("user32.dll")
	procGetWindowLongPtrW   = modUser32.NewProc("GetWindowLongPtrW")
	procGetWindowLongW      = modUser32.NewProc("GetWindowLongW")
	procSetWindowLongPtrW   = modUser32.NewProc("SetWindowLongPtrW")
	procSetWindowLongW      = modUser32.NewProc("SetWindowLongW")
	procSetWindowPosWin     = modUser32.NewProc("SetWindowPos")
)

func getWindowLongStyle(hwnd uintptr) uintptr {
	idx := int32(winGWLStyle)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		v, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(idx))
		return v
	}
	v, _, _ := procGetWindowLongW.Call(hwnd, uintptr(idx))
	return v
}

func setWindowLongStyle(hwnd, style uintptr) {
	idx := int32(winGWLStyle)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		_, _, _ = procSetWindowLongPtrW.Call(hwnd, uintptr(idx), style)
		return
	}
	_, _, _ = procSetWindowLongW.Call(hwnd, uintptr(idx), style)
}

func repairMainWindowStyleBits(style uintptr) (uintptr, bool) {
	if style&winRequiredMainFrameStyle == winRequiredMainFrameStyle && style&winWSPopup == 0 {
		return style, false
	}
	fixed := (style &^ winWSPopup) | winRequiredMainFrameStyle
	return fixed, fixed != style
}

// ensureMainWindowChrome guarantees that the Windows native title bar, resize
// frame, and minimize/maximize/close buttons remain enabled on the main window.
func ensureMainWindowChrome(win *application.WebviewWindow) {
	if win == nil || win.IsFullscreen() {
		return
	}
	hwnd := uintptr(win.NativeWindow())
	if hwnd == 0 {
		return
	}
	cur := getWindowLongStyle(hwnd)
	if cur == 0 {
		return
	}
	fixed, changed := repairMainWindowStyleBits(cur)
	if !changed {
		return
	}
	log.Printf("handraw: restoring Windows main window frame style bits (was=0x%x, new=0x%x)", cur, fixed)
	setWindowLongStyle(hwnd, fixed)
	_, _, _ = procSetWindowPosWin.Call(
		hwnd, 0, 0, 0, 0, 0,
		winSWPFrameChanged|winSWPNoMove|winSWPNoSize|winSWPNoZOrder|winSWPNoActivate,
	)
}
