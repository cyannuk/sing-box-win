//go:build windows

package app

import (
	"strings"

	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"

	"github.com/cyannuk/sing-box-win/core"
)

const (
	logTimerID   = 1
	logTimerMs   = 400
	maxEditChars = 4 << 20 // reload from the buffer beyond this
)

// logView is the content of the main window: a read-only log and two buttons.
type logView struct {
	wnd   *ui.Main
	logs  *core.LogBuffer
	edit  *ui.Edit
	copy  *ui.Button
	clear *ui.Button
	font  win.HFONT
	seq   uint64
	chars int
}

func newLogView(wnd *ui.Main, logs *core.LogBuffer) *logView {
	v := &logView{wnd: wnd, logs: logs}
	width, height := ui.Dpi(760, 420)
	margin, _ := ui.Dpi(8, 8)
	buttonW, buttonH := ui.Dpi(110, 26)
	v.edit = ui.NewEdit(wnd, ui.OptsEdit().
		Position(margin, margin).
		Width(width-2*margin).
		Height(height-3*margin-buttonH).
		Layout(ui.LAY_RESIZE_RESIZE).
		CtrlStyle(co.ES_MULTILINE|co.ES_READONLY|co.ES_AUTOVSCROLL|co.ES_AUTOHSCROLL|co.ES_NOHIDESEL).
		WndStyle(co.WS_CHILD|co.WS_VISIBLE|co.WS_TABSTOP|co.WS_VSCROLL|co.WS_HSCROLL))
	v.copy = ui.NewButton(wnd, ui.OptsButton().
		Text("Копировать всё").
		Position(margin, height-margin-buttonH).
		Width(buttonW).Height(buttonH).
		Layout(ui.LAY_HOLD_MOVE))
	v.clear = ui.NewButton(wnd, ui.OptsButton().
		Text("Очистить").
		Position(2*margin+buttonW, height-margin-buttonH).
		Width(buttonW).Height(buttonH).
		Layout(ui.LAY_HOLD_MOVE))
	return v
}

func (v *logView) events() {
	v.wnd.On().WmTimer(logTimerID, v.refresh)
	v.copy.On().BnClicked(v.copyAll)
	v.clear.On().BnClicked(func() {
		v.logs.Clear()
		v.edit.SetText("")
		v.seq, v.chars = 0, 0
	})
}

// created is called from WM_CREATE once the controls exist.
func (v *logView) created() {
	v.edit.LimitText(0x7ffffffe)
	lf := win.LOGFONT{}
	_, size := ui.Dpi(0, 14)
	lf.Height = -int32(size)
	lf.SetFaceName("Consolas")
	if font, err := win.CreateFontIndirect(&lf); err == nil {
		v.font = font
		v.edit.Hwnd().SendMessage(co.WM_SETFONT, win.WPARAM(font), 1)
	}
}

func (v *logView) show() {
	hWnd := v.wnd.Hwnd()
	v.refresh()
	_ = hWnd.SetTimer(logTimerID, logTimerMs)
	hWnd.ShowWindow(co.SW_SHOWNORMAL)
	hWnd.SetForegroundWindow()
}

func (v *logView) hide() {
	hWnd := v.wnd.Hwnd()
	_ = hWnd.KillTimer(logTimerID)
	hWnd.ShowWindow(co.SW_HIDE)
}

func (v *logView) refresh() {
	lines, next, reset := v.logs.Since(v.seq)
	v.seq = next
	if len(lines) == 0 && !reset {
		return
	}
	text := strings.Join(lines, "\r\n")
	if reset || v.chars+len(text) > maxEditChars {
		all, next, _ := v.logs.Since(0)
		v.seq = next
		text = strings.Join(all, "\r\n")
		if text != "" {
			text += "\r\n"
		}
		v.edit.SetText(text)
		v.chars = len(text)
		v.scrollToEnd()
		return
	}
	text += "\r\n"
	hEdit := v.edit.Hwnd()
	length, _ := hEdit.GetWindowTextLength()
	hEdit.SendMessage(co.EM_SETSEL, win.WPARAM(length), win.LPARAM(length))
	sendText(hEdit, co.EM_REPLACESEL, 0, text)
	v.chars += len(text)
}

func (v *logView) scrollToEnd() {
	hEdit := v.edit.Hwnd()
	length, _ := hEdit.GetWindowTextLength()
	hEdit.SendMessage(co.EM_SETSEL, win.WPARAM(length), win.LPARAM(length))
	hEdit.SendMessage(co.EM_SCROLLCARET, 0, 0)
}

func (v *logView) copyAll() {
	all, _, _ := v.logs.Since(0)
	text := strings.Join(all, "\r\n")
	clip, err := win.OpenClipboard(v.wnd.Hwnd())
	if err != nil {
		return
	}
	defer clip.CloseClipboard()
	_ = clip.EmptyClipboard()
	units := utf16WithNul(text)
	data := make([]byte, len(units)*2)
	for i, u := range units {
		data[2*i], data[2*i+1] = byte(u), byte(u>>8)
	}
	_ = clip.SetClipboardData(co.CF_UNICODETEXT, data)
}
