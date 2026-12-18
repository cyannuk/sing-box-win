//go:build windows

// Package sys wraps the Windows facilities the tray application needs:
// single instance, elevation, autostart, shell helpers.
package sys

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	AppName   = "sing-box-win"
	mutexName = `Local\sing-box-win-instance`
	runKey    = `Software\Microsoft\Windows\CurrentVersion\Run`
)

var ErrAlreadyRunning = errors.New("already running")

// Instance holds the single-instance mutex.
type Instance struct{ handle windows.Handle }

// AcquireInstance takes the single-instance mutex, waiting up to wait for a
// previous instance (e.g. the one that relaunched us elevated) to exit.
func AcquireInstance(wait time.Duration) (*Instance, error) {
	name, _ := windows.UTF16PtrFromString(mutexName)
	handle, err := windows.CreateMutex(nil, false, name)
	if handle == 0 {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			// The mutex belongs to an elevated instance: its default DACL
			// gives this unelevated process no access.
			return nil, ErrAlreadyRunning
		}
		return nil, err
	}
	timeout := uint32(wait / time.Millisecond)
	event, err := windows.WaitForSingleObject(handle, timeout)
	switch event {
	case windows.WAIT_OBJECT_0, windows.WAIT_ABANDONED:
		return &Instance{handle}, nil
	case uint32(windows.WAIT_TIMEOUT):
		windows.CloseHandle(handle)
		return nil, ErrAlreadyRunning
	default:
		windows.CloseHandle(handle)
		return nil, fmt.Errorf("wait for instance mutex: %w", err)
	}
}

func (i *Instance) Release() {
	if i != nil && i.handle != 0 {
		windows.ReleaseMutex(i.handle)
		windows.CloseHandle(i.handle)
		i.handle = 0
	}
}

func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Abs(exe)
}

// ErrCancelled is returned by RelaunchElevated when the user declines UAC.
var ErrCancelled = errors.New("elevation cancelled")

// RelaunchElevated starts this executable with the "runas" verb.
func RelaunchElevated(args ...string) error {
	exe, err := executable()
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	params, _ := windows.UTF16PtrFromString(joinArgs(args))
	dir, _ := windows.UTF16PtrFromString(filepath.Dir(exe))
	err = windows.ShellExecute(0, verb, file, params, dir, windows.SW_SHOWNORMAL)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return ErrCancelled
	}
	return err
}

// OpenPath opens a folder or file with its default handler.
func OpenPath(path string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, _ := windows.UTF16PtrFromString(path)
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

func joinArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = windows.EscapeArg(arg)
	}
	return strings.Join(quoted, " ")
}

// --- autostart ---------------------------------------------------------------
//
// Unelevated: a value under HKCU\...\Run. Elevated: a Task Scheduler logon
// task with the highest privileges, so a TUN profile starts at logon without
// a UAC prompt. Disabling removes both.

const AutostartArg = "--autostart"

// AutostartOptions say whom autostart is for and how to start.
type AutostartOptions struct {
	// UserSID is the account the logon task runs for; an elevated instance
	// may run as another administrator (over-the-shoulder UAC), so it gets
	// the SID of the user who started the application. Empty: this process.
	UserSID string
	// Args follow AutostartArg: the data directory and the ssh user.
	Args []string
}

// CurrentUserSID is the SID of the account this process runs as.
func CurrentUserSID() string {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return ""
	}
	return user.User.Sid.String()
}

func AutostartEnabled() bool {
	if key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE); err == nil {
		defer key.Close()
		if _, _, err := key.GetStringValue(AppName); err == nil {
			return true
		}
	}
	return schtasks("/Query", "/TN", AppName) == nil
}

// AutostartIsTask reports whether autostart uses the elevated scheduled task.
func AutostartIsTask() bool {
	return schtasks("/Query", "/TN", AppName) == nil
}

func SetAutostart(enable bool, options AutostartOptions) error {
	if !enable {
		var errs []error
		if key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
			if err := key.DeleteValue(AppName); err != nil && !errors.Is(err, registry.ErrNotExist) {
				errs = append(errs, err)
			}
			key.Close()
		}
		if AutostartIsTask() {
			if err := schtasks("/Delete", "/F", "/TN", AppName); err != nil {
				errs = append(errs, fmt.Errorf("remove scheduled task (needs administrator rights): %w", err))
			}
		}
		return errors.Join(errs...)
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	args := joinArgs(append([]string{AutostartArg}, options.Args...))
	if IsElevated() {
		userSID := options.UserSID
		if userSID == "" {
			userSID = CurrentUserSID()
		}
		if err := createLogonTask(exe, args, userSID); err != nil {
			return err
		}
		_ = removeRunValue()
		return nil
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(AppName, windows.EscapeArg(exe)+" "+args)
}

func removeRunValue() error {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.DeleteValue(AppName)
}

// createLogonTask registers the elevated logon task for the account with
// userSID (the task XML accepts a SID as UserId).
func createLogonTask(exe, args, userSID string) error {
	user := userSID
	if user == "" {
		user = os.Getenv("USERDOMAIN") + `\` + os.Getenv("USERNAME")
	}
	xml := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Triggers>
    <LogonTrigger><Enabled>true</Enabled><UserId>` + xmlEscape(user) + `</UserId></LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + xmlEscape(user) + `</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + xmlEscape(exe) + `</Command>
      <Arguments>` + xmlEscape(args) + `</Arguments>
    </Exec>
  </Actions>
</Task>`
	file, err := os.CreateTemp("", "sing-box-win-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	// schtasks expects UTF-16LE with BOM for this declaration.
	encoded := windows.StringToUTF16(xml)
	buf := make([]byte, 0, 2+len(encoded)*2)
	buf = append(buf, 0xff, 0xfe)
	for _, u := range encoded[:len(encoded)-1] {
		buf = append(buf, byte(u), byte(u>>8))
	}
	if _, err := file.Write(buf); err != nil {
		file.Close()
		return err
	}
	file.Close()
	return schtasks("/Create", "/F", "/TN", AppName, "/XML", file.Name())
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

func schtasks(args ...string) error {
	cmd := exec.Command("schtasks.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}
