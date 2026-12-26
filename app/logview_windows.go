//go:build windows

package app

import (
	"strings"
	"unicode/utf16"

	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"

	"github.com/cyannuk/sing-box-win/core"
)

const (
	logLines     = 5000 // kept by the log buffer
	logTimerID   = 1
	logTimerMs   = 400
	maxEditChars = 4 << 20 // UTF-16 units; reload from the buffer beyond this
	// The window is reloaded from the buffer once it holds a quarter more
	// lines than the buffer, so it shows about the last logLines lines.
	maxEditLines = logLines + logLines/4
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
	chars int // UTF-16 units in the edit control
	lines int // lines in the edit control
}

func newLogView(wnd *ui.Main, logs *core.LogBuffer) *logView {
	v := &logView{wnd: wnd, logs: logs}
	// Positions are set by layout on WM_SIZE. windigo's own Layout is not used:
	// it skips WM_SIZE when the client area is back at its original size, so
	// after maximize and restore the controls kept the maximized geometry and
	// the edit covered the buttons.
	v.edit = ui.NewEdit(wnd, ui.OptsEdit().
		CtrlStyle(co.ES_MULTILINE|co.ES_READONLY|co.ES_AUTOVSCROLL|co.ES_AUTOHSCROLL|co.ES_NOHIDESEL).
		WndStyle(co.WS_CHILD|co.WS_VISIBLE|co.WS_TABSTOP|co.WS_VSCROLL|co.WS_HSCROLL))
	v.copy = ui.NewButton(wnd, ui.OptsButton().Text("Копировать всё"))
	v.clear = ui.NewButton(wnd, ui.OptsButton().Text("Очистить"))
	return v
}

// layout places the controls in a client area of the given size: the edit
// fills it above a row of buttons at the bottom.
func (v *logView) layout(size win.SIZE) {
	margin, _ := ui.Dpi(8, 8)
	buttonW, buttonH := ui.Dpi(110, 26)
	width, height := int(size.Cx), int(size.Cy)
	editW := max(width-2*margin, 0)
	editH := max(height-3*margin-buttonH, 0)
	buttonY := max(height-margin-buttonH, 0)
	hdwp, err := win.BeginDeferWindowPos(3)
	if err != nil {
		return
	}
	place := func(hWnd win.HWND, x, y, cx, cy int) {
		if hdwp == 0 {
			return
		}
		// DeferWindowPos may move the structure: continue with the handle it
		// returns, 0 after a failure (the whole batch is then dropped).
		hdwp, _ = hdwp.DeferWindowPos(hWnd, win.HWND(0),
			win.POINT{X: int32(x), Y: int32(y)}, win.SIZE{Cx: int32(cx), Cy: int32(cy)},
			co.SWP_NOZORDER|co.SWP_NOACTIVATE)
	}
	place(v.edit.Hwnd(), margin, margin, editW, editH)
	place(v.copy.Hwnd(), margin, buttonY, buttonW, buttonH)
	place(v.clear.Hwnd(), 2*margin+buttonW, buttonY, buttonW, buttonH)
	if hdwp != 0 {
		_ = hdwp.EndDeferWindowPos()
	}
}

func (v *logView) events() {
	v.wnd.On().WmSize(func(p ui.WmSize) {
		if p.Request() != co.SIZE_REQ_MINIMIZED {
			v.layout(p.ClientAreaSize())
		}
	})
	v.wnd.On().WmTimer(logTimerID, v.refresh)
	v.copy.On().BnClicked(v.copyAll)
	v.clear.On().BnClicked(func() {
		v.logs.Clear()
		v.edit.SetText("")
		v.seq, v.chars, v.lines = 0, 0, 0
	})
}

// created is called from WM_CREATE once the controls exist.
func (v *logView) created() {
	if rc, err := v.wnd.Hwnd().GetClientRect(); err == nil {
		v.layout(win.SIZE{Cx: rc.Right, Cy: rc.Bottom})
	}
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

// destroyed is called from WM_DESTROY.
func (v *logView) destroyed() {
	if v.font != 0 {
		_ = v.font.DeleteObject()
		v.font = 0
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
	text := strings.Join(lines, "\r\n") + "\r\n"
	if reset || v.chars+utf16Len(text) > maxEditChars || v.lines+len(lines) > maxEditLines {
		all, next, _ := v.logs.Since(0)
		v.seq = next
		text = strings.Join(all, "\r\n")
		if text != "" {
			text += "\r\n"
		}
		v.edit.SetText(text)
		v.chars, v.lines = utf16Len(text), len(all)
		v.scrollToEnd()
		return
	}
	hEdit := v.edit.Hwnd()
	length, _ := hEdit.GetWindowTextLength()
	hEdit.SendMessage(co.EM_SETSEL, win.WPARAM(length), win.LPARAM(length))
	sendText(hEdit, co.EM_REPLACESEL, 0, text)
	v.chars += utf16Len(text)
	v.lines += len(lines)
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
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
