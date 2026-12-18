//go:build windows

// Package app is the tray user interface.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"

	"github.com/cyannuk/sing-box-win/core"
	"github.com/cyannuk/sing-box-win/icon"
	"github.com/cyannuk/sing-box-win/importer"
	"github.com/cyannuk/sing-box-win/profile"
	"github.com/cyannuk/sing-box-win/sys"
)

const (
	ClassName    = "sing-box-win.main"
	ActivateName = "sing-box-win.activate"
	title        = "sing-box-win"

	wmRunQueued = co.WM_APP + 2
)

// Options are the command line decisions passed from main.
type Options struct {
	StartProfile string // --start: start this profile right away
	UserSID      string // the user who started the application, for autostart
}

type App struct {
	opts     Options
	store    *profile.Store
	settings profile.Settings
	logs     *core.LogBuffer
	runner   *core.Runner

	wnd  *ui.Main
	log  *logView
	tray *tray

	taskbarCreated co.WM
	activateMsg    co.WM

	queueMu sync.Mutex
	queue   []func()

	state       core.State
	profile     string
	lastError   error
	exiting     bool
	relaunching bool

	// connectivity check of the running profile (probe_windows.go)
	probeCancel     context.CancelFunc
	probeGeneration uint64
	probeResults    map[string]error // last round: tag → nil when reachable
	probeWarned     bool             // skipped check_* tags were logged

	stateChanges uint64 // counts onState calls; a menu built before one is stale

	autostart      bool // cached sys.AutostartEnabled
	autostartKnown bool // false while it is being queried or changed

	settingsLoaded bool   // settings.json was read successfully once
	settingsError  string // the last settings.json error logged

	// latency and speed checks from the menu (speed_windows.go), one at a time
	speedCancel     context.CancelFunc
	speedGeneration uint64
	speedJob        string // what runs, for «Остановить»
	speedStatus     string // progress for the tooltip
}

func New(store *profile.Store, opts Options) *App {
	logs := core.NewLogBuffer(logLines)
	a := &App{
		opts:   opts,
		store:  store,
		logs:   logs,
		runner: core.NewRunner(logs),
	}
	a.reloadSettings()
	a.taskbarCreated, _ = win.RegisterWindowMessage("TaskbarCreated")
	a.activateMsg, _ = win.RegisterWindowMessage(ActivateName)

	// The main window is the (initially hidden) log window; it also owns the
	// tray icon and receives its callbacks.
	a.wnd = ui.NewMain(
		ui.OptsMain().
			ClassName(ClassName).
			Title(title + " — журнал").
			Size(ui.Dpi(760, 420)).
			Style(co.WS_CAPTION | co.WS_SYSMENU | co.WS_CLIPCHILDREN | co.WS_BORDER |
				co.WS_MINIMIZEBOX | co.WS_MAXIMIZEBOX | co.WS_SIZEBOX).
			CmdShow(co.SW_HIDE).
			Center(true),
	)
	a.log = newLogView(a.wnd, logs)
	a.events()
	a.runner.OnState(func(state core.State, profile string, err error) {
		a.post(func() { a.onState(state, profile, err) })
	})
	return a
}

// Run blocks in the message loop until the application exits.
func (a *App) Run() int {
	return a.wnd.RunAsMain()
}

// post runs fn on the UI thread asynchronously. windigo's UiThread is
// synchronous (SendMessage); using it from core callbacks while the UI
// thread waits on the core would deadlock.
func (a *App) post(fn func()) {
	a.queueMu.Lock()
	a.queue = append(a.queue, fn)
	a.queueMu.Unlock()
	_ = a.wnd.Hwnd().PostMessage(wmRunQueued, 0, 0)
}

func (a *App) runQueued() {
	a.queueMu.Lock()
	queue := a.queue
	a.queue = nil
	a.queueMu.Unlock()
	for _, fn := range queue {
		fn()
	}
}

func (a *App) events() {
	on := a.wnd.On()
	on.WmCreate(func(_ ui.WmCreate) int {
		hWnd := a.wnd.Hwnd()
		allowMessage(hWnd, a.taskbarCreated)
		allowMessage(hWnd, a.activateMsg)
		a.tray = newTray(hWnd)
		a.updateTray()
		a.log.created()
		a.post(a.startup)
		return 0
	})
	on.Wm(wmRunQueued, func(_ ui.Wm) uintptr {
		a.runQueued()
		return 0
	})
	on.Wm(wmTrayCallback, func(p ui.Wm) uintptr {
		switch co.WM(uint32(p.LParam) & 0xffff) {
		case co.WM_LBUTTONUP, co.WM_RBUTTONUP:
			a.showMenu()
		}
		return 0
	})
	if a.taskbarCreated != 0 {
		on.Wm(a.taskbarCreated, func(_ ui.Wm) uintptr {
			if a.tray != nil && !a.exiting {
				a.tray.Add()
			}
			return 0
		})
	}
	if a.activateMsg != 0 {
		on.Wm(a.activateMsg, func(_ ui.Wm) uintptr {
			a.tray.Notify(title, "Приложение уже запущено — меню в области уведомлений.", false)
			return 0
		})
	}
	on.WmClose(func() { a.log.hide() }) // closing the log window only hides it
	on.WmEndSession(func(p ui.WmEndSession) {
		if p.IsSessionBeingEnded() {
			// Callbacks only post, so a synchronous stop cannot deadlock.
			a.runner.Stop()
			a.tray.Remove()
		}
	})
	on.WmDestroy(func() {
		a.log.destroyed()
		if a.tray != nil {
			a.tray.Destroy()
		}
	})
	a.log.events()
}

// startup runs once the window exists.
func (a *App) startup() {
	a.refreshAutostart()
	names, _ := a.store.List()
	switch {
	case a.opts.StartProfile != "":
		a.startProfile(a.opts.StartProfile)
	case a.settings.StartOnLaunch && a.settings.LastProfile != "":
		a.startProfile(a.settings.LastProfile)
	case len(names) == 0:
		a.tray.Notify(title, "Профилей пока нет. Скопируйте ссылку vless:// или ssh://, либо содержимое WireGuard .conf и выберите «Импорт из буфера обмена».", false)
	}
}

// --- state -------------------------------------------------------------------

func (a *App) onState(state core.State, profile string, err error) {
	a.state, a.profile = state, profile
	a.stateChanges++
	if state == core.StateRunning {
		a.startProbe()
	} else {
		a.stopProbe()
	}
	a.stopSpeed() // a check is tied to the core instance it started on
	if err != nil {
		a.lastError = err
		a.tray.Notify("Не удалось запустить «"+profile+"»", err.Error(), true)
	} else if state == core.StateStarting || state == core.StateRunning {
		a.lastError = nil
	}
	a.updateTray()
	if a.exiting {
		switch state {
		case core.StateRunning: // exit was requested while the core was starting
			go a.runner.Stop()
		case core.StateStopped:
			a.wnd.Hwnd().DestroyWindow()
		}
	}
}

func (a *App) updateTray() {
	if a.tray == nil || a.exiting || a.relaunching {
		return // the icon is removed: Set would add it back
	}
	kind, tip := icon.Stopped, title+": остановлен"
	switch a.state {
	case core.StateStarting:
		kind, tip = icon.Starting, title+": запуск «"+a.profile+"»…"
	case core.StateStopping:
		kind, tip = icon.Starting, title+": остановка…"
	case core.StateRunning:
		kind, tip = icon.Running, title+": «"+a.profile+"»"
		if sys.IsElevated() {
			tip += " (администратор)"
		}
		if failed, first := a.probeFailures(); len(failed) == 1 {
			kind = icon.Failed
			tip += "\n«" + failed[0] + "» недоступен: " + first.Error()
		} else if len(failed) > 1 {
			kind = icon.Failed
			tip += "\nнедоступны: «" + strings.Join(failed, "», «") + "»"
		}
		if a.speedStatus != "" {
			tip += "\nПроверка: " + a.speedStatus
		}
	default:
		if a.lastError != nil {
			kind, tip = icon.Failed, title+": ошибка — "+a.lastError.Error()
		}
	}
	a.tray.Set(kind, tip)
}

func (a *App) busy() bool {
	return a.state == core.StateStarting || a.state == core.StateStopping || a.exiting || a.relaunching
}

// --- actions -----------------------------------------------------------------

func (a *App) startProfile(name string) {
	if a.busy() {
		return
	}
	content, err := a.store.Load(name)
	if err != nil {
		a.fail(name, fmt.Errorf("профиль не найден: %w", err))
		return
	}
	content, warnings, err := a.store.Prepare(content)
	if err != nil {
		a.fail(name, err)
		return
	}
	for _, warning := range warnings {
		a.logs.Append("[app] " + name + ": " + warning)
	}
	options, err := core.Parse(content)
	if err != nil {
		a.fail(name, err)
		return
	}
	if core.NeedsElevation(options) && !sys.IsElevated() {
		a.relaunchElevated(name) // the elevated instance remembers the profile
		return
	}
	a.settings.LastProfile = name
	a.saveSettings()
	a.logs.Append("[app] starting profile " + name)
	// busy() at once: the runner's own state change arrives through post.
	a.state, a.profile = core.StateStarting, name
	a.updateTray()
	go a.runner.Start(name, options)
}

func (a *App) fail(name string, err error) {
	a.lastError = err
	a.logs.Append("[app] " + name + ": " + err.Error())
	a.tray.Notify("Профиль «"+name+"»", err.Error(), true)
	a.updateTray()
}

// relaunchElevated replaces this process with an elevated one that starts
// the TUN profile. The running profile is stopped only once the user has
// accepted UAC: declining keeps the current connection. The new instance
// waits up to 30 s for our single-instance mutex, so the ports are free by
// the time it starts the core.
func (a *App) relaunchElevated(name string) {
	err := sys.RelaunchElevated(append(a.userArgs(), "--elevated", "--user-sid", a.opts.UserSID, "--start", name)...)
	if err != nil {
		if errors.Is(err, sys.ErrCancelled) {
			err = errors.New("для TUN нужны права администратора, запрос UAC отклонён")
		}
		a.fail(name, err)
		return
	}
	a.relaunching = true
	a.tray.Remove()
	go func() {
		a.runner.Stop()
		a.post(func() { a.wnd.Hwnd().DestroyWindow() })
	}()
}

func (a *App) toggle() {
	switch a.state {
	case core.StateRunning:
		go a.runner.Stop()
	case core.StateStopped:
		if a.settings.LastProfile == "" {
			a.tray.Notify(title, "Сначала выберите или импортируйте профиль.", false)
			return
		}
		a.startProfile(a.settings.LastProfile)
	}
}

// restart re-reads the running profile (with its $include fragments and
// ssh_config) and starts it again; Runner.Start stops the old instance first.
func (a *App) restart() {
	if a.state != core.StateRunning || a.busy() {
		return
	}
	a.logs.Append("[app] restarting profile " + a.profile)
	a.startProfile(a.profile)
}

func (a *App) exit() {
	if a.exiting {
		return
	}
	a.exiting = true
	a.log.hide()
	a.tray.Remove()
	if a.state == core.StateStopped {
		a.wnd.Hwnd().DestroyWindow()
		return
	}
	go a.runner.Stop() // onState(StateStopped) destroys the window
}

// reloadSettings takes the fields edited by hand (check_*,
// speed_test_config_url) from settings.json as it is now. The first call, at
// startup, takes the whole file. When the file cannot be read, the settings
// in memory are kept, the error is logged and false is returned.
func (a *App) reloadSettings() bool {
	fresh, err := a.store.ReadSettings()
	if err != nil {
		if a.settingsError != err.Error() {
			a.settingsError = err.Error()
			a.logs.Append("[app] " + err.Error() + "; the file is left as is until it is fixed")
		}
		if !a.settingsLoaded {
			a.settings = fresh // the defaults
		}
		return false
	}
	a.settingsError = ""
	if !a.settingsLoaded {
		a.settings, a.settingsLoaded = fresh, true
		return true
	}
	a.settings.CheckOutbound, a.settings.CheckInbound = fresh.CheckOutbound, fresh.CheckInbound
	a.settings.SpeedTestConfigURL = fresh.SpeedTestConfigURL
	return true
}

// saveSettings writes the settings changed from the menu. An invalid
// settings.json is not overwritten: it would lose what the user wrote there.
func (a *App) saveSettings() {
	if !a.reloadSettings() {
		a.tray.Notify(title, "settings.json содержит ошибку, настройка не сохранена (подробности в журнале).", true)
		return
	}
	if err := a.store.SaveSettings(a.settings); err != nil {
		a.logs.Append("[app] save settings: " + err.Error())
	}
}

func (a *App) showLogs() {
	a.log.show()
}

func (a *App) editProfile(name string) {
	path := filepath.Join(a.store.ProfilesDir(), name+".json")
	cmd := exec.Command("notepad.exe", path)
	if err := cmd.Start(); err != nil {
		a.tray.Notify(title, err.Error(), true)
		return
	}
	go cmd.Wait()
}

// userArgs make another instance (elevated, at logon) use this one's data
// directory and ssh user.
func (a *App) userArgs() []string {
	return []string{"--data", a.store.Dir, "--user-home", a.store.SSH.Home, "--user-name", a.store.SSH.User}
}

// refreshAutostart queries the autostart state off the UI thread: the
// scheduled task is checked by running schtasks.exe, too slow for every
// menu opening.
func (a *App) refreshAutostart() {
	a.autostartKnown = false
	go func() {
		enabled := sys.AutostartEnabled()
		a.post(func() { a.autostart, a.autostartKnown = enabled, true })
	}()
}

func (a *App) toggleAutostart() {
	if !a.autostartKnown {
		return
	}
	enable := !a.autostart
	a.autostartKnown = false // grayed until the change is done
	options := sys.AutostartOptions{UserSID: a.opts.UserSID, Args: a.userArgs()}
	go func() {
		err := sys.SetAutostart(enable, options)
		enabled := sys.AutostartEnabled()
		a.post(func() {
			a.autostart, a.autostartKnown = enabled, true
			if err != nil {
				a.tray.Notify("Автозапуск", err.Error(), true)
			}
		})
	}()
}

// --- import ------------------------------------------------------------------

func (a *App) importClipboard() {
	text, err := a.readClipboard()
	if err != nil {
		a.tray.Notify("Импорт", "Буфер обмена не содержит текста.", true)
		return
	}
	a.importText(text, "imported")
}

func (a *App) readClipboard() (string, error) {
	clip, err := win.OpenClipboard(a.wnd.Hwnd())
	if err != nil {
		return "", err
	}
	defer clip.CloseClipboard()
	data, err := clip.GetClipboardData(co.CF_UNICODETEXT)
	if err != nil {
		return "", err
	}
	return decodeUTF16Bytes(data), nil
}

func (a *App) importFile() {
	path, ok := openFileDialog(a.wnd.Hwnd())
	if !ok {
		return
	}
	content, err := os.ReadFile(path)
	if err != nil {
		a.tray.Notify("Импорт", err.Error(), true)
		return
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	a.importText(string(content), name)
}

// importText stores every recognized node (or a full JSON profile) as a
// profile. fallbackName names full profiles and .conf files.
func (a *App) importText(text, fallbackName string) {
	result, err := importer.Parse(text)
	if err != nil {
		a.tray.Notify("Импорт не удался", err.Error(), true)
		return
	}
	a.resolvePins(result.Nodes, func(nodes []importer.Node, failed []string) {
		result.Nodes = nodes
		result.Skipped = append(result.Skipped, failed...)
		a.saveImport(result, fallbackName)
	})
}

// saveImport stores what importText recognized.
func (a *App) saveImport(result importer.Result, fallbackName string) {
	type pending struct {
		name    string
		content []byte
	}
	var profiles []pending
	if result.Profile != nil {
		resolved, _, err := a.store.Prepare(result.Profile)
		if err == nil {
			_, err = core.Parse(resolved)
		}
		if err != nil {
			a.tray.Notify("Профиль не принят", err.Error(), true)
			return
		}
		profiles = append(profiles, pending{fallbackName, result.Profile})
	}
	for _, node := range result.Nodes {
		content, err := importer.BuildProfile(node, a.settings.ImportWithTun)
		if err == nil {
			_, err = core.Parse(content)
		}
		if err != nil {
			result.Skipped = append(result.Skipped, node.Name+": "+err.Error())
			continue
		}
		name := node.Name
		if node.Endpoint && fallbackName != "imported" {
			name = fallbackName // a .conf file is better known by its file name
		}
		profiles = append(profiles, pending{name, content})
	}
	var saved []string
	for _, p := range profiles {
		name, err := a.store.Create(p.name, p.content)
		if err != nil {
			result.Skipped = append(result.Skipped, p.name+": "+err.Error())
			continue
		}
		saved = append(saved, name)
	}
	for _, skipped := range result.Skipped {
		a.logs.Append("[app] import skipped: " + skipped)
	}
	if len(saved) == 0 {
		a.tray.Notify("Импорт не удался", strings.Join(result.Skipped, "\n"), true)
		return
	}
	if a.state == core.StateStopped {
		a.settings.LastProfile = saved[0]
		a.saveSettings()
	}
	message := "Добавлено: " + strings.Join(saved, ", ")
	if len(result.Skipped) > 0 {
		message += fmt.Sprintf("\nПропущено: %d (подробности в журнале)", len(result.Skipped))
	}
	a.tray.Notify("Импорт", message, len(result.Skipped) > 0)
}
