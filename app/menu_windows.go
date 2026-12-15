//go:build windows

package app

import (
	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/win"

	"github.com/cyannuk/sing-box-win/core"
	"github.com/cyannuk/sing-box-win/sys"
)

const (
	cmdToggle = iota + 1
	cmdImportClipboard
	cmdImportFile
	cmdImportWithTun
	cmdOpenFolder
	cmdEditProfile
	cmdLogs
	cmdAutostart
	cmdStartOnLaunch
	cmdExit
	cmdRestart

	cmdProfileBase = 1000
)

func flagIf(condition bool, flag uint32) uint32 {
	if condition {
		return flag
	}
	return 0
}

func (a *App) showMenu() {
	if a.exiting {
		return
	}
	menu, err := win.CreatePopupMenu()
	if err != nil {
		return
	}
	defer menu.DestroyMenu()

	names, _ := a.store.List()
	busy := a.busy()

	status := "Остановлен"
	switch a.state {
	case core.StateRunning:
		status = "Работает: " + a.profile
	case core.StateStarting:
		status = "Запуск: " + a.profile
	case core.StateStopping:
		status = "Остановка…"
	}
	appendMenu(menu, mfString|mfGrayed, 0, status)
	appendMenu(menu, mfSeparator, 0, "")

	if a.state == core.StateRunning {
		appendMenu(menu, mfString|flagIf(busy, mfGrayed), cmdToggle, "Остановить")
		appendMenu(menu, mfString|flagIf(busy, mfGrayed), cmdRestart, "Перезапустить")
	} else {
		label := "Запустить"
		if a.settings.LastProfile != "" {
			label += " «" + a.settings.LastProfile + "»"
		}
		appendMenu(menu, mfString|flagIf(busy || a.settings.LastProfile == "", mfGrayed), cmdToggle, label)
	}

	profiles, _ := win.CreatePopupMenu() // owned by menu, destroyed with it
	if len(names) == 0 {
		appendMenu(profiles, mfString|mfGrayed, 0, "(нет профилей)")
	}
	current := a.settings.LastProfile
	if a.state != core.StateStopped {
		current = a.profile
	}
	for i, name := range names {
		appendMenu(profiles, mfString|flagIf(name == current, mfChecked)|flagIf(busy, mfGrayed),
			uintptr(cmdProfileBase+i), name)
	}
	appendMenu(profiles, mfSeparator, 0, "")
	appendMenu(profiles, mfString|flagIf(current == "", mfGrayed), cmdEditProfile, "Редактировать текущий…")
	appendMenu(profiles, mfString, cmdOpenFolder, "Открыть папку профилей")
	appendMenu(menu, mfPopup, uintptr(profiles), "Профили")

	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, mfString, cmdImportClipboard, "Импорт из буфера обмена")
	appendMenu(menu, mfString, cmdImportFile, "Импорт из файла…")
	appendMenu(menu, mfString|flagIf(a.settings.ImportWithTun, mfChecked), cmdImportWithTun, "Импортировать с TUN")
	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, mfString, cmdLogs, "Журнал")
	appendMenu(menu, mfString|flagIf(sys.AutostartEnabled(), mfChecked), cmdAutostart, "Запускать при входе в Windows")
	appendMenu(menu, mfString|flagIf(a.settings.StartOnLaunch, mfChecked), cmdStartOnLaunch, "Подключаться при запуске")
	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, mfString, cmdExit, "Выход")

	hWnd := a.wnd.Hwnd()
	x, y, align := menuPosition(hWnd)
	hWnd.SetForegroundWindow() // otherwise the menu does not close on outside clicks
	cmd, _ := menu.TrackPopupMenu(co.TPM_RETURNCMD|co.TPM_NONOTIFY|co.TPM_RIGHTBUTTON|align, x, y, hWnd)
	_ = hWnd.PostMessage(co.WM_NULL, 0, 0)
	a.command(cmd, names)
}

func (a *App) command(cmd int, names []string) {
	switch {
	case cmd == 0:
	case cmd >= cmdProfileBase && cmd-cmdProfileBase < len(names):
		name := names[cmd-cmdProfileBase]
		if a.state == core.StateRunning && a.profile == name {
			return
		}
		a.startProfile(name)
	case cmd == cmdToggle:
		a.toggle()
	case cmd == cmdRestart:
		a.restart()
	case cmd == cmdImportClipboard:
		a.importClipboard()
	case cmd == cmdImportFile:
		a.importFile()
	case cmd == cmdImportWithTun:
		a.settings.ImportWithTun = !a.settings.ImportWithTun
		a.saveSettings()
	case cmd == cmdOpenFolder:
		if err := sys.OpenPath(a.store.ProfilesDir()); err != nil {
			a.tray.Notify(title, err.Error(), true)
		}
	case cmd == cmdEditProfile:
		current := a.settings.LastProfile
		if a.state != core.StateStopped {
			current = a.profile
		}
		if current != "" {
			a.editProfile(current)
		}
	case cmd == cmdLogs:
		a.showLogs()
	case cmd == cmdAutostart:
		a.toggleAutostart()
	case cmd == cmdStartOnLaunch:
		a.settings.StartOnLaunch = !a.settings.StartOnLaunch
		a.saveSettings()
	case cmd == cmdExit:
		a.exit()
	}
}

// menuGap separates the tray menu from the taskbar, in 96-DPI pixels.
const menuGap = 8

// menuPosition places the tray menu next to the cursor but clear of the
// taskbar: when the click is on a taskbar at the bottom (top) of the monitor,
// the menu ends (starts) menuGap above (below) the taskbar edge.
func menuPosition(hWnd win.HWND) (x, y int, align co.TPM) {
	pos, _ := win.GetCursorPos()
	x, y = int(pos.X), int(pos.Y)
	info, err := win.MonitorFromPoint(pos, co.MONITOR_DEFAULTTONEAREST).GetMonitorInfo()
	if err != nil {
		return x, y, co.TPM_TOPALIGN
	}
	gap := menuGap
	if dpi := hWnd.GetDpiForWindow(); dpi > 0 {
		gap = menuGap * dpi / 96
	}
	work := info.RcWork
	switch {
	case pos.Y >= work.Bottom:
		return x, int(work.Bottom) - gap, co.TPM_BOTTOMALIGN
	case pos.Y < work.Top:
		return x, int(work.Top) + gap, co.TPM_TOPALIGN
	default: // taskbar on the left or right
		return x, y - gap, co.TPM_BOTTOMALIGN
	}
}
