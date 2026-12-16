package main

// Settings and data files live in %LOCALAPPDATA%\Reclaim, so the exe can sit
// anywhere (Downloads, Program Files, a USB stick).

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type CustomTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	Days int    `json:"days"` // 0 = everything inside, N = only items older than N days
}

type Settings struct {
	Custom  []CustomTarget `json:"custom"`
	Protect []string       `json:"protect"` // folders Reclaim must never delete from
	Never   []string       `json:"never"`   // cleanup item ids that are never selected or cleaned in bulk
	Speed   string         `json:"speed"`   // gentle | balanced | max
}

var settingsMu sync.Mutex

func dataDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "Reclaim")
}

func dataFile(name string) string { return filepath.Join(dataDir(), name) }

func writeData(name string, v any) error {
	os.MkdirAll(dataDir(), 0o755)
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := dataFile(name + ".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dataFile(name))
}

// readData loads a data file. A file that can't be parsed is set aside as
// name.bad instead of being silently overwritten by the next save.
func readData(name string, v any) error {
	b, err := os.ReadFile(dataFile(name))
	if err != nil && !os.IsNotExist(err) { // another program may have it open for a moment
		time.Sleep(50 * time.Millisecond)
		b, err = os.ReadFile(dataFile(name))
	}
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	s := strings.TrimPrefix(string(b), "\xef\xbb\xbf") // tolerate a UTF-8 BOM
	if strings.TrimSpace(s) == "" {
		return nil
	}
	if err = json.Unmarshal([]byte(s), v); err != nil {
		os.WriteFile(dataFile(name+".bad"), b, 0o644)
	}
	return err
}

// errSettings is returned for every delete while settings.json exists but
// can't be read: nobody knows then which folders and items are protected.
const errSettings = errString("Reclaim can't read its settings file (settings.json), so it doesn't know which folders you protected. Nothing is deleted until that file is repaired or reset")

// loadSettings returns the settings, or the defaults if there are none or they
// can't be read. Code that deletes must use checkSettings.
func loadSettings() Settings {
	s, _ := checkSettings()
	return s
}

func checkSettings() (Settings, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return readSettings()
}

// readSettings must be called with settingsMu held.
func readSettings() (Settings, error) {
	var s Settings
	var bad error
	if readData("settings.json", &s) != nil {
		s, bad = Settings{}, errSettings
	}
	if _, ok := scanSpeeds[s.Speed]; !ok {
		s.Speed = "balanced"
	}
	s.Custom, s.Protect, s.Never = nonNil(s.Custom), nonNil(s.Protect), nonNil(s.Never)
	return s, bad
}

// resetSettings starts over with the defaults. The old file stays next to it
// as settings.json.bad.
func resetSettings() error {
	settingsMu.Lock()
	err := os.Rename(dataFile("settings.json"), dataFile("settings.json.bad"))
	settingsMu.Unlock()
	protectCache.Lock()
	protectCache.key = ""
	protectCache.Unlock()
	return err
}

// changeSettings loads, changes and saves the settings as one step.
func changeSettings(f func(s *Settings) error) error {
	err := func() error {
		settingsMu.Lock()
		defer settingsMu.Unlock()
		s, err := readSettings()
		if err != nil { // saving now would overwrite what can still be repaired
			return err
		}
		if err := f(&s); err != nil {
			return err
		}
		return writeData("settings.json", s)
	}()
	// After releasing settingsMu: userProtected takes the two locks the other way round.
	protectCache.Lock()
	protectCache.key = ""
	protectCache.Unlock()
	return err
}

// ---- folders the user protected ----

var protectCache struct {
	sync.Mutex
	key  string
	list []string
	err  error
}

// userProtected returns the protected paths, as written and as resolved.
func userProtected() ([]string, error) {
	key := dataFile("settings.json")
	protectCache.Lock()
	defer protectCache.Unlock()
	if protectCache.key != key {
		s, err := checkSettings()
		protectCache.key, protectCache.list, protectCache.err = key, withReal(s.Protect), err
	}
	return protectCache.list, protectCache.err
}

// protectSkip returns the skip function for measuring and cleaning: true for
// every path the user protected. It is nil when there are none. While the
// settings can't be read it skips everything.
func protectSkip() func(string) bool {
	list, err := userProtected()
	if err != nil {
		return func(string) bool { return true }
	}
	if len(list) == 0 {
		return nil
	}
	return func(p string) bool {
		for _, d := range list {
			if under(p, d) {
				return true
			}
		}
		return false
	}
}

func addProtected(path string) error {
	path = strings.TrimSpace(path)
	if r := pathFormReason(path); r != "" {
		return errString(r)
	}
	path = filepath.Clean(path)
	if !exists(path) {
		return errString("folder not found")
	}
	return changeSettings(func(s *Settings) error {
		for _, p := range s.Protect {
			if strings.EqualFold(p, path) {
				return errString("already protected")
			}
		}
		s.Protect = append(s.Protect, path)
		return nil
	})
}

func removeProtected(path string) error {
	return changeSettings(func(s *Settings) error {
		s.Protect = slices.DeleteFunc(s.Protect, func(p string) bool { return strings.EqualFold(p, path) })
		return nil
	})
}

// setNever adds or removes a cleanup item from the "never clean" list.
func setNever(id string, never bool) error {
	return changeSettings(func(s *Settings) error {
		s.Never = slices.DeleteFunc(s.Never, func(x string) bool { return x == id })
		if never {
			s.Never = append(s.Never, id)
		}
		return nil
	})
}

func setSpeed(speed string) error {
	if _, ok := scanSpeeds[speed]; !ok {
		return errString("unknown scan speed")
	}
	if err := changeSettings(func(s *Settings) error { s.Speed = speed; return nil }); err != nil {
		return err
	}
	setScanSpeed(speed)
	return nil
}

func addCustom(name, path string, days int) (CustomTarget, error) {
	path = filepath.Clean(strings.TrimSpace(path))
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		return CustomTarget{}, errString("folder not found")
	}
	if r := customReason(path, days); r != "" {
		return CustomTarget{}, errString(r)
	}
	if strings.TrimSpace(name) == "" {
		name = filepath.Base(path)
	}
	h := sha1.Sum([]byte(strings.ToLower(path)))
	ct := CustomTarget{ID: "custom-" + hex.EncodeToString(h[:4]), Name: strings.TrimSpace(name), Path: path, Days: max(0, days)}
	return ct, changeSettings(func(s *Settings) error {
		s.Custom = slices.DeleteFunc(s.Custom, func(c CustomTarget) bool { return c.ID == ct.ID })
		s.Custom = append(s.Custom, ct)
		return nil
	})
}

// customReason says why path can't be a custom cleanup folder, or "" if it can.
// Its contents must be deletable, and emptying it must not wipe a protected
// folder: Documents, Desktop, the profile, OneDrive or a drive root can only be
// added as sub-folders. The one exception is Downloads with an age limit
// ("downloads older than N days"), a common and deliberate choice.
func customReason(path string, days int) string {
	if r := protectedReason(filepath.Join(path, "x")); r != "" {
		return r
	}
	if protectedReason(path) == "" {
		return ""
	}
	if days > 0 {
		rp, ok := realPath(path)
		for _, d := range withReal([]string{downloadsFolder(), filepath.Join(os.Getenv("USERPROFILE"), "Downloads")}) {
			if ok && strings.EqualFold(rp, filepath.Clean(d)) {
				return ""
			}
		}
	}
	return "This folder is protected and can't be emptied as a whole. Add one of its sub-folders instead (Downloads can be added with an age limit)."
}

func removeCustom(id string) error {
	return changeSettings(func(s *Settings) error {
		s.Custom = slices.DeleteFunc(s.Custom, func(c CustomTarget) bool { return c.ID == id })
		return nil
	})
}

// ---- cleanup history ----

type HistItem struct {
	Name  string  `json:"name"`
	Freed float64 `json:"freed"`
}
type HistEntry struct {
	Date    string     `json:"date"`
	Freed   float64    `json:"freed"`
	Seconds int        `json:"seconds"`
	Source  string     `json:"source,omitempty"` // app | cli | schedule | folders | search | map
	Action  string     `json:"action,omitempty"` // "" = cleanup, delete, recycle
	Failed  int        `json:"failed,omitempty"`
	More    int        `json:"more,omitempty"` // items left out of the list
	Items   []HistItem `json:"items"`
}

var histMu sync.Mutex

func loadHistory() []HistEntry {
	histMu.Lock()
	defer histMu.Unlock()
	var h []HistEntry
	readData("history.json", &h)
	return nonNil(h)
}

func addHistory(e HistEntry) {
	histMu.Lock()
	defer histMu.Unlock()
	var h []HistEntry
	readData("history.json", &h)
	h = append([]HistEntry{e}, h...)
	if len(h) > 200 {
		h = h[:200]
	}
	writeData("history.json", h)
}
