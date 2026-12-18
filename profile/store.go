// Package profile stores sing-box JSON profiles and application settings
// under %APPDATA%\sing-box-win.
package profile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	sjson "github.com/sagernet/sing/common/json"

	"github.com/cyannuk/sing-box-win/include"
	"github.com/cyannuk/sing-box-win/sshconfig"
)

const appName = "sing-box-win"

type Store struct {
	Dir string // root data directory
	// SSH is the user whose ~/.ssh/config and known_hosts fill ssh outbounds.
	SSH sshconfig.Env
}

// NewStore opens the data directory dir, or %APPDATA%\sing-box-win when dir
// is empty. An elevated instance gets dir from the instance that relaunched
// it: with over-the-shoulder UAC it runs as another user with another APPDATA.
func NewStore(dir string) (*Store, error) {
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(base, appName)
	}
	store := &Store{Dir: dir}
	if err := os.MkdirAll(store.ProfilesDir(), 0o755); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *Store) ProfilesDir() string { return filepath.Join(s.Dir, "profiles") }

func (s *Store) path(name string) string {
	return filepath.Join(s.ProfilesDir(), name+".json")
}

// List returns profile names (file names without .json), sorted.
func (s *Store) List() ([]string, error) {
	entries, err := os.ReadDir(s.ProfilesDir())
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
			continue
		}
		if name := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())); validName(name) {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	return names, nil
}

func (s *Store) Load(name string) ([]byte, error) {
	if !validName(name) {
		return nil, errors.New("invalid profile name")
	}
	return os.ReadFile(s.path(name))
}

// LoadResolved loads a profile and expands its {"$include": "path"}
// placeholders; relative paths resolve against the data directory.
func (s *Store) LoadResolved(name string) ([]byte, error) {
	content, err := s.Load(name)
	if err != nil {
		return nil, err
	}
	return s.Resolve(content)
}

// Prepare turns stored profile content into what the core gets: includes
// are expanded, then ssh outbounds without "server" are filled from
// ssh_config. Warnings are non-fatal notes for the log.
func (s *Store) Prepare(content []byte) ([]byte, []string, error) {
	content, err := s.Resolve(content)
	if err != nil {
		return nil, nil, fmt.Errorf("$include: %w", err)
	}
	return sshconfig.Apply(content, s.SSH)
}

// Resolve expands {"$include": "path"} placeholders in profile content.
func (s *Store) Resolve(content []byte) ([]byte, error) {
	return include.Resolve(content, s.Dir)
}

// Create saves content under a free name derived from name and returns it.
func (s *Store) Create(name string, content []byte) (string, error) {
	base := SanitizeName(name)
	if base == "" {
		base = "profile"
	}
	candidate := base
	for i := 2; ; i++ {
		_, err := os.Stat(s.path(candidate))
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return "", err
		}
		suffix := " (" + strconv.Itoa(i) + ")"
		candidate = SanitizeName(truncate(base, maxNameLength-len(suffix))) + suffix
	}
	return candidate, os.WriteFile(s.path(candidate), content, 0o600)
}

// Save overwrites an existing profile. The previous content is kept in
// "<name>.json.bak" (not listed as a profile).
func (s *Store) Save(name string, content []byte) error {
	if !validName(name) {
		return errors.New("invalid profile name")
	}
	path := s.path(name)
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".bak", old, 0o600); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// maxNameLength limits the names given to imported profiles, in runes.
const maxNameLength = 64

// reservedNames are Windows device names: "CON.json" opens the console.
var reservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true,
	"COM0": true, "COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT0": true, "LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
	"COM¹": true, "COM²": true, "COM³": true, "LPT¹": true, "LPT²": true, "LPT³": true,
}

// validName reports whether name can be a profile: a plain Windows file
// name, with no path, no trailing dot or space (Windows drops them, so the
// name would refer to another file) and no device name. Names of any length
// are accepted, so that profiles placed by hand can be loaded.
func validName(name string) bool {
	if name == "" || strings.TrimSpace(name) != name || strings.TrimRight(name, ". ") != name {
		return false
	}
	for _, r := range name {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return false
		}
	}
	return !isReserved(name)
}

func isReserved(name string) bool {
	stem, _, _ := strings.Cut(name, ".") // "nul.txt" is the device too
	return reservedNames[strings.ToUpper(strings.TrimRight(stem, " "))]
}

// SanitizeName makes name a valid profile name of at most maxNameLength
// runes; the result is empty when nothing usable is left.
func SanitizeName(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			b.WriteRune('_')
			continue
		}
		b.WriteRune(r)
	}
	// Truncate first: the cut may end with a dot or a space.
	result := strings.TrimRight(truncate(b.String(), maxNameLength), ". ")
	if result != "" && isReserved(result) {
		result = strings.TrimRight(truncate("_"+result, maxNameLength), ". ")
	}
	return result
}

func truncate(s string, runes int) string {
	if r := []rune(s); len(r) > runes {
		return string(r[:runes])
	}
	return s
}

type Settings struct {
	LastProfile string `json:"last_profile,omitempty"`
	// ImportWithTun selects whether imported nodes get a TUN inbound.
	ImportWithTun bool `json:"import_with_tun"`
	// StartOnLaunch starts LastProfile when the application starts.
	StartOnLaunch bool `json:"start_on_launch,omitempty"`
	// CheckOutbound lists the outbounds the connectivity check goes through;
	// tags absent from the running profile are skipped, and with none left
	// the outbound is chosen automatically. Edited by hand, so it is re-read
	// before use. A single string is accepted as well.
	CheckOutbound StringList `json:"check_outbound,omitempty"`
	// CheckInbound lists inbounds (mixed, tun with auto_route) checked the
	// way an application uses them, so routing rules apply.
	CheckInbound StringList `json:"check_inbound,omitempty"`
	// SpeedTestConfigURL is the networkquality configuration (Apple's format)
	// of the speed test; empty means Apple's servers. Edited by hand, re-read
	// before each test.
	SpeedTestConfigURL string `json:"speed_test_config_url,omitempty"`
}

// StringList is a JSON array of strings that also accepts a single string.
type StringList []string

func (l *StringList) UnmarshalJSON(content []byte) error {
	var single string
	if err := json.Unmarshal(content, &single); err == nil {
		*l = nil
		if single != "" {
			*l = StringList{single}
		}
		return nil
	}
	var list []string // the raw value may keep a trailing comma
	if err := sjson.UnmarshalContext(context.Background(), content, &list); err != nil {
		return err
	}
	*l = list
	return nil
}

func (s *Store) settingsPath() string { return filepath.Join(s.Dir, "settings.json") }

// ReadSettings reads settings.json. The file is edited by hand, so comments
// and trailing commas are accepted, as in profiles. A missing file gives the
// defaults; an unreadable or invalid one gives the defaults and the error.
func (s *Store) ReadSettings() (Settings, error) {
	settings := Settings{ImportWithTun: true}
	content, err := os.ReadFile(s.settingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err == nil {
		err = sjson.UnmarshalContext(context.Background(), content, &settings)
	}
	if err != nil {
		return Settings{ImportWithTun: true}, fmt.Errorf("settings.json: %w", err)
	}
	return settings, nil
}

// LoadSettings is ReadSettings that falls back to the defaults on errors.
func (s *Store) LoadSettings() Settings {
	settings, _ := s.ReadSettings()
	return settings
}

func (s *Store) SaveSettings(settings Settings) error {
	content, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.settingsPath() + ".tmp"
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.settingsPath())
}
