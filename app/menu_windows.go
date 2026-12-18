//go:build windows

package app

import (
	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/win"

	"github.com/cyannuk/sing-box-win/core"
	"github.com/cyannuk/sing-box-win/profile"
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
	cmdLatencyAll
	cmdSpeedStop

	cmdProfileBase = 1000
	cmdReplaceBase = 2000
	cmdSpeedBase   = 3000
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
	built := a.stateChanges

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
	speed := a.speedMenu(menu)

	profiles, _ := win.CreatePopupMenu() // owned by menu, destroyed with it
	if len(names) == 0 {
		appendMenu(profiles, mfString|mfGrayed, 0, "(нет профилей)")
	}
	current := a.currentProfile()
	for i, name := range names {
		appendMenu(profiles, mfString|flagIf(name == current, mfChecked)|flagIf(busy, mfGrayed),
			uintptr(cmdProfileBase+i), name)
	}
	appendMenu(profiles, mfSeparator, 0, "")
	appendMenu(profiles, mfString|flagIf(current == "", mfGrayed), cmdEditProfile, "Редактировать текущий…")
	nodes := a.replaceMenu(profiles, current, busy)
	appendMenu(profiles, mfString, cmdOpenFolder, "Открыть папку профилей")
	appendMenu(menu, mfPopup, uintptr(profiles), "Профили")

	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, mfString, cmdImportClipboard, "Импорт из буфера обмена")
	appendMenu(menu, mfString, cmdImportFile, "Импорт из файла…")
	appendMenu(menu, mfString|flagIf(a.settings.ImportWithTun, mfChecked), cmdImportWithTun, "Импортировать с TUN")
	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, mfString, cmdLogs, "Журнал")
	appendMenu(menu, mfString|flagIf(a.autostart, mfChecked)|flagIf(!a.autostartKnown, mfGrayed), cmdAutostart, "Запускать при входе в Windows")
	appendMenu(menu, mfString|flagIf(a.settings.StartOnLaunch, mfChecked), cmdStartOnLaunch, "Подключаться при запуске")
	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, mfString, cmdExit, "Выход")

	hWnd := a.wnd.Hwnd()
	x, y, align := menuPosition(hWnd)
	hWnd.SetForegroundWindow() // otherwise the menu does not close on outside clicks
	cmd, _ := menu.TrackPopupMenu(co.TPM_RETURNCMD|co.TPM_NONOTIFY|co.TPM_RIGHTBUTTON|align, x, y, hWnd)
	_ = hWnd.PostMessage(co.WM_NULL, 0, 0)
	// The modal menu loop still runs posted work: the core may have stopped,
	// failed or restarted while the menu was open, and the items that act on
	// it describe the old state.
	if a.stateChanges != built && dependsOnState(cmd) {
		return
	}
	a.command(cmd, names, current, nodes, speed)
}

func dependsOnState(cmd int) bool {
	return cmd == cmdToggle || cmd == cmdRestart || cmd == cmdLatencyAll || cmd == cmdSpeedStop ||
		cmd >= cmdProfileBase
}

func (a *App) command(cmd int, names []string, current string, nodes []profile.Node, speed []core.SpeedTarget) {
	switch {
	case cmd == 0:
	case cmd >= cmdProfileBase && cmd-cmdProfileBase < len(names):
		name := names[cmd-cmdProfileBase]
		if a.state == core.StateRunning && a.profile == name {
			return
		}
		a.startProfile(name)
	case cmd >= cmdReplaceBase && cmd-cmdReplaceBase < len(nodes):
		a.replaceNode(current, nodes[cmd-cmdReplaceBase].Tag)
	case cmd >= cmdSpeedBase && cmd-cmdSpeedBase < len(speed):
		a.speedTest(speed[cmd-cmdSpeedBase])
	case cmd == cmdLatencyAll:
		a.latencyAll(speed)
	case cmd == cmdSpeedStop:
		a.stopSpeed()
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

// replaceMenu appends the «Заменить из буфера» submenu: the servers of the
// current profile, each replaced by the link in the clipboard. It returns
// the nodes in command order.
func (a *App) replaceMenu(parent win.HMENU, current string, busy bool) []profile.Node {
	const label = "Заменить узел из буфера"
	if current == "" {
		appendMenu(parent, mfString|mfGrayed, 0, label)
		return nil
	}
	nodes, err := a.profileNodes(current)
	submenu, _ := win.CreatePopupMenu() // owned by parent
	switch {
	case err != nil:
		appendMenu(submenu, mfString|mfGrayed, 0, "(профиль не читается)")
	case len(nodes) == 0:
		appendMenu(submenu, mfString|mfGrayed, 0, "(нет узлов)")
	}
	for i, node := range nodes {
		text := node.Tag + " (" + node.Type + ")"
		if node.Included {
			text += " — из $include"
		}
		appendMenu(submenu, mfString|flagIf(busy || node.Included, mfGrayed), uintptr(cmdReplaceBase+i), text)
	}
	appendMenu(parent, mfPopup, uintptr(submenu), label)
	return nodes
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
