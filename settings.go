package main

// Settings and data files live in %LOCALAPPDATA%\Reclaim, so the exe can sit
// anywhere (Downloads, Program Files, a USB stick).

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type CustomTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	Days int    `json:"days"` // 0 = everything inside, N = only items older than N days
}

type Settings struct {
	Custom []CustomTarget `json:"custom"`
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

func readData(name string, v any) {
	if b, err := os.ReadFile(dataFile(name)); err == nil {
		json.Unmarshal([]byte(strings.TrimPrefix(string(b), "\xef\xbb\xbf")), v) // tolerate a UTF-8 BOM
	}
}

func loadSettings() Settings {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	var s Settings
	readData("settings.json", &s)
	return s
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
	settingsMu.Lock()
	defer settingsMu.Unlock()
	var s Settings
	readData("settings.json", &s)
	for i, c := range s.Custom {
		if c.ID == ct.ID {
			s.Custom = append(s.Custom[:i], s.Custom[i+1:]...)
			break
		}
	}
	s.Custom = append(s.Custom, ct)
	return ct, writeData("settings.json", s)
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
	settingsMu.Lock()
	defer settingsMu.Unlock()
	var s Settings
	readData("settings.json", &s)
	out := s.Custom[:0]
	for _, c := range s.Custom {
		if c.ID != id {
			out = append(out, c)
		}
	}
	s.Custom = out
	return writeData("settings.json", s)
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
	Source  string     `json:"source,omitempty"` // app | cli | schedule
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
