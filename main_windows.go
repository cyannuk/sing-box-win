//go:build windows

package main

import (
	"errors"
	"flag"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/win"

	"github.com/cyannuk/sing-box-win/app"
	"github.com/cyannuk/sing-box-win/profile"
	"github.com/cyannuk/sing-box-win/sshconfig"
	"github.com/cyannuk/sing-box-win/sys"
)

func main() {
	runtime.LockOSThread()
	// The file open dialog is a COM object; windigo does not initialize COM.
	if _, err := win.CoInitializeEx(co.COINIT_APARTMENTTHREADED | co.COINIT_DISABLE_OLE1DDE); err == nil {
		defer win.CoUninitialize()
	}

	start := flag.String("start", "", "start the given profile")
	elevated := flag.Bool("elevated", false, "relaunched elevated by a previous instance")
	dataDir := flag.String("data", "", "data directory (default %APPDATA%\\sing-box-win)")
	userHome := flag.String("user-home", "", "home directory with .ssh (default: current user)")
	userName := flag.String("user-name", "", "local user name for ssh (default: current user)")
	userSID := flag.String("user-sid", "", "account of the user who started the application (set by the unelevated instance)")
	flag.Bool("autostart", false, "launched at logon") // accepted; autostart starts like any launch
	flag.Parse()

	wait := time.Duration(0)
	if *elevated {
		wait = 30 * time.Second // the previous instance is shutting down
	}
	instance, err := sys.AcquireInstance(wait)
	if errors.Is(err, sys.ErrAlreadyRunning) {
		activateRunning()
		return
	}
	if err != nil {
		fatal(err)
	}
	defer instance.Release()

	store, err := profile.NewStore(*dataDir)
	if err != nil {
		fatal(err)
	}
	store.SSH = sshEnv(*userHome, *userName)
	// Relative paths in profiles (rule-set files, cache_file) resolve here.
	if err := os.Chdir(store.Dir); err != nil {
		fatal(err)
	}
	if *userSID == "" {
		*userSID = sys.CurrentUserSID()
	}
	app.New(store, app.Options{StartProfile: *start, UserSID: *userSID}).Run()
}

// sshEnv describes whose OpenSSH files fill ssh outbounds. The elevated
// instance receives the values of the user who started the application.
func sshEnv(home, name string) sshconfig.Env {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if name == "" {
		if current, err := user.Current(); err == nil {
			name = current.Username
			if i := strings.LastIndexByte(name, '\\'); i >= 0 { // DOMAIN\user
				name = name[i+1:]
			}
		}
	}
	env := sshconfig.Env{Home: home, User: name}
	if programData := os.Getenv("ProgramData"); programData != "" {
		env.SystemDir = filepath.Join(programData, "ssh")
	}
	return env
}

func activateRunning() {
	msg, err := win.RegisterWindowMessage(app.ActivateName)
	if err != nil {
		return
	}
	if hWnd, ok := win.FindWindow(win.ClassNameStr(app.ClassName), ""); ok {
		_ = hWnd.PostMessage(msg, 0, 0)
	}
}

func fatal(err error) {
	_, _ = win.HWND(0).MessageBox(err.Error(), "sing-box-win", co.MB_ICONERROR)
	os.Exit(1)
}
