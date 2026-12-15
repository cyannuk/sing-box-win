//go:build windows

package app

import (
	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/win"
	"github.com/rodrigocfd/windigo/x/cosh"
	"github.com/rodrigocfd/windigo/x/winsh"

	"github.com/cyannuk/sing-box-win/icon"
)

const (
	trayID         = 1
	wmTrayCallback = co.WM_APP + 1
)

type tray struct {
	hWnd  win.HWND
	icons map[icon.Kind]win.HICON
	kind  icon.Kind
	tip   string
	added bool
}

func newTray(hWnd win.HWND) *tray {
	t := &tray{hWnd: hWnd, icons: map[icon.Kind]win.HICON{}}
	size := int(win.GetSystemMetrics(co.SM_CXSMICON))
	if size <= 0 {
		size = 16
	}
	for _, kind := range []icon.Kind{icon.Stopped, icon.Starting, icon.Running, icon.Failed} {
		hIcon, err := win.CreateIconFromResourceEx(icon.PNG(kind, size), 0x0003_0000,
			win.SIZE{Cx: int32(size), Cy: int32(size)}, co.LR_DEFAULTCOLOR)
		if err == nil {
			t.icons[kind] = hIcon
		}
	}
	return t
}

func (t *tray) data(flags cosh.NIF) *winsh.NOTIFYICONDATA {
	nid := &winsh.NOTIFYICONDATA{}
	nid.SetCbSize()
	nid.HWnd = t.hWnd
	nid.UID = trayID
	nid.UFlags = flags
	return nid
}

// Add (re)creates the icon, e.g. after Explorer restarted.
func (t *tray) Add() {
	nid := t.data(cosh.NIF_MESSAGE | cosh.NIF_ICON | cosh.NIF_TIP)
	nid.UCallbackMessage = wmTrayCallback
	nid.HIcon = t.icons[t.kind]
	nid.SetSzTip(t.tip)
	t.added = winsh.Shell_NotifyIcon(cosh.NIM_ADD, nid) == nil
}

func (t *tray) Set(kind icon.Kind, tip string) {
	t.kind = kind
	t.tip = truncate(tip, 127)
	if !t.added {
		t.Add()
		return
	}
	nid := t.data(cosh.NIF_ICON | cosh.NIF_TIP)
	nid.HIcon = t.icons[kind]
	nid.SetSzTip(t.tip)
	_ = winsh.Shell_NotifyIcon(cosh.NIM_MODIFY, nid)
}

// Notify shows a balloon / toast notification.
func (t *tray) Notify(title, text string, isError bool) {
	nid := t.data(cosh.NIF_INFO)
	nid.SetSzInfoTitle(truncate(title, 63))
	nid.SetSzInfo(truncate(text, 255))
	nid.DwInfoFlags = cosh.NIIF_INFO
	if isError {
		nid.DwInfoFlags = cosh.NIIF_ERROR
	}
	_ = winsh.Shell_NotifyIcon(cosh.NIM_MODIFY, nid)
}

func (t *tray) Remove() {
	if t.added {
		_ = winsh.Shell_NotifyIcon(cosh.NIM_DELETE, t.data(0))
		t.added = false
	}
}

func (t *tray) Destroy() {
	t.Remove()
	for _, hIcon := range t.icons {
		hIcon.DestroyIcon()
	}
}

func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}
