package main

// Startup apps: lists programs that start with Windows and turns them on/off
// exactly like Task Manager does (the StartupApproved registry flags), so the
// change is fully reversible and nothing is deleted.

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

type StartupItem struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Command string `json:"command"`
	Path    string `json:"path"`
	Source  string `json:"source"`
	Enabled bool   `json:"enabled"`
	Admin   bool   `json:"admin"` // needs admin to change
	Missing bool   `json:"missing"`
	Running bool   `json:"running"`
}

const (
	runKey      = `Software\Microsoft\Windows\CurrentVersion\Run`
	run32Key    = `Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run`
	approvedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\`
)

type startupSource struct {
	label    string
	root     syscall.Handle
	key      string // Run key ("" for a folder)
	folder   string
	approval string // StartupApproved sub key
	admin    bool
}

func startupSources() []startupSource {
	return []startupSource{
		{"Registry (you)", syscall.HKEY_CURRENT_USER, runKey, "", "Run", false},
		{"Registry (all users)", syscall.HKEY_LOCAL_MACHINE, runKey, "", "Run", true},
		{"Registry (all users, 32-bit)", syscall.HKEY_LOCAL_MACHINE, run32Key, "", "Run32", true},
		{"Startup folder (you)", syscall.HKEY_CURRENT_USER, "", filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\Startup`), "StartupFolder", false},
		{"Startup folder (all users)", syscall.HKEY_LOCAL_MACHINE, "", filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs\StartUp`), "StartupFolder", true},
	}
}

// exeFromCommand extracts the program path from a Run command line.
func exeFromCommand(cmd string) string {
	cmd = strings.TrimSpace(expandEnv(cmd))
	if strings.HasPrefix(cmd, `"`) {
		if i := strings.Index(cmd[1:], `"`); i >= 0 {
			return cmd[1 : i+1]
		}
		return strings.Trim(cmd, `"`)
	}
	for i := 0; i+4 <= len(cmd); i++ { // byte offsets of cmd itself: ToLower can change lengths
		if strings.EqualFold(cmd[i:i+4], ".exe") {
			return cmd[:i+4]
		}
	}
	if i := strings.IndexByte(cmd, ' '); i > 0 {
		return cmd[:i]
	}
	return cmd
}

func approvalStates(src startupSource) map[string]bool {
	m := map[string]bool{}
	for _, v := range regValues(src.root, approvedKey+src.approval) {
		if len(v.Data) > 0 {
			m[strings.ToLower(v.Name)] = v.Data[0]&1 == 0 // 02/06 = on, 03/07 = off
		}
	}
	return m
}

func listStartup() []StartupItem {
	procs := runningProcs()
	items := []StartupItem{}
	for si, src := range startupSources() {
		states := approvalStates(src)
		add := func(name, command, path string) {
			on, ok := states[strings.ToLower(name)]
			if !ok {
				on = true
			}
			it := StartupItem{ID: string(rune('0'+si)) + "|" + name, Name: strings.TrimSuffix(name, ".lnk"), Command: command, Path: path, Source: src.label, Enabled: on, Admin: src.admin}
			if path != "" && filepath.IsAbs(path) {
				it.Missing = !exists(path)
				it.Running = procs[strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))]
			}
			items = append(items, it)
		}
		if src.key != "" {
			for _, v := range regValues(src.root, src.key) {
				if c := regString(v); c != "" {
					add(v.Name, c, exeFromCommand(c))
				}
			}
		} else {
			for _, e := range readDir(src.folder) {
				if !e.dir && !strings.EqualFold(e.name, "desktop.ini") {
					p := filepath.Join(src.folder, e.name)
					add(e.name, p, p)
				}
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name) })
	return items
}

// setStartup turns one startup item on or off.
func setStartup(id string, enable bool) error {
	i := strings.IndexByte(id, '|')
	if i != 1 {
		return errString("unknown item")
	}
	srcs := startupSources()
	si := int(id[0] - '0')
	if si < 0 || si >= len(srcs) {
		return errString("unknown item")
	}
	src, name := srcs[si], id[2:]
	// the item must really exist in that source
	found := false
	for _, it := range listStartup() {
		if it.ID == id {
			found = true
			break
		}
	}
	if !found {
		return errString("startup item not found")
	}
	data := make([]byte, 12)
	if enable {
		data[0] = 2
	} else {
		data[0] = 3
		ft := syscall.NsecToFiletime(time.Now().UnixNano())
		binary.LittleEndian.PutUint32(data[4:], ft.LowDateTime)
		binary.LittleEndian.PutUint32(data[8:], ft.HighDateTime)
	}
	if err := regSetBinary(src.root, approvedKey+src.approval, name, data); err != nil {
		if src.admin {
			return errString("needs administrator rights (use 'Restart as admin')")
		}
		return err
	}
	return nil
}
