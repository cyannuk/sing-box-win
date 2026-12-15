//go:build windows

package app

import (
	"unicode/utf16"
	"unsafe"

	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/win"
	"golang.org/x/sys/windows"
)

// Win32 calls windigo does not wrap.
var (
	user32                          = windows.NewLazySystemDLL("user32.dll")
	procAppendMenuW                 = user32.NewProc("AppendMenuW")
	procChangeWindowMessageFilterEx = user32.NewProc("ChangeWindowMessageFilterEx")
)

const (
	mfString    = 0x0000
	mfGrayed    = 0x0001
	mfChecked   = 0x0008
	mfPopup     = 0x0010
	mfSeparator = 0x0800
	mfDefault   = 0x1000 // MFS_DEFAULT, applied through SetMenuDefaultItem instead

	msgfltAllow = 1
)

func appendMenu(menu win.HMENU, flags uint32, id uintptr, text string) {
	var textPtr *uint16
	if text != "" {
		textPtr, _ = windows.UTF16PtrFromString(text)
	}
	procAppendMenuW.Call(uintptr(menu), uintptr(flags), id, uintptr(unsafe.Pointer(textPtr)))
}

// allowMessage lets a lower-integrity process (Explorer for TaskbarCreated,
// an unelevated second instance) post msg to an elevated window.
func allowMessage(hWnd win.HWND, msg co.WM) {
	procChangeWindowMessageFilterEx.Call(uintptr(hWnd), uintptr(msg), msgfltAllow, 0)
}

// sendText sends a message whose lParam is a NUL-terminated UTF-16 string.
func sendText(hWnd win.HWND, msg co.WM, wParam uintptr, text string) {
	ptr, _ := windows.UTF16PtrFromString(text)
	hWnd.SendMessage(msg, win.WPARAM(wParam), win.LPARAM(unsafe.Pointer(ptr)))
}

func decodeUTF16Bytes(data []byte) string {
	units := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		u := uint16(data[i]) | uint16(data[i+1])<<8
		if u == 0 {
			break
		}
		units = append(units, u)
	}
	return string(utf16.Decode(units))
}

func utf16WithNul(s string) []uint16 {
	return append(utf16.Encode([]rune(s)), 0)
}
