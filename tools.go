package main

// System tools: official Windows maintenance commands, run on request only.
// Nothing here runs automatically; each tool explains what it does first.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Tool struct {
	ID     string `json:"id"`
	Group  string `json:"group"`
	Name   string `json:"name"`
	Desc   string `json:"desc"`
	Admin  bool   `json:"admin"`
	Risk   string `json:"risk"`   // safe | caution
	Action string `json:"action"` // run | open
	Button string `json:"button"`
	Detail string `json:"detail,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
	Status string `json:"status"` // idle | running | done | error
	Output string `json:"output,omitempty"`
	Secs   int    `json:"secs,omitempty"`
}

type toolRun struct {
	status string
	out    *lockedBuf
	start  time.Time
	secs   int
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := strings.ReplaceAll(l.b.String(), "\r\n", "\n")
	// keep only the last state of progress lines that use \r
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		if j := strings.LastIndex(strings.TrimRight(ln, "\r"), "\r"); j >= 0 {
			lines[i] = ln[j+1:]
		}
	}
	s = strings.TrimSpace(strings.Join(lines, "\n"))
	if len(s) > 6000 {
		s = "…" + s[len(s)-6000:]
	}
	return s
}

type Tools struct {
	mu   sync.Mutex
	runs map[string]*toolRun
}

const taskName = `Reclaim\Weekly safe cleanup`

func scheduleExists() bool { return hiddenCmd("schtasks", "/Query", "/TN", taskName).Run() == nil }

// rootFileSize finds a hidden system file in the root of the system drive.
func rootFileSize(name string) int64 {
	for _, e := range readDir(systemDrive() + `:\`) {
		if strings.EqualFold(e.name, name) {
			return e.Size
		}
	}
	return -1
}

func (t *Tools) list() []Tool {
	hib := rootFileSize("hiberfil.sys")
	page := rootFileSize("pagefile.sys")
	sched := scheduleExists()
	tools := []Tool{
		{ID: "restore-point", Group: "Safety", Name: "Create a restore point", Desc: "Saves a Windows System Restore point you can roll back to. Good to do before big cleanups. (Windows allows one every 24 hours.)", Admin: true, Risk: "safe", Action: "run", Button: "Create"},
		{ID: "dism-analyze", Group: "Windows component store", Name: "Analyze component store (WinSxS)", Desc: "Asks Windows how much of the WinSxS folder can be reclaimed. Read-only. Takes 1-3 minutes.", Admin: true, Risk: "safe", Action: "run", Button: "Analyze"},
		{ID: "dism-cleanup", Group: "Windows component store", Name: "Clean up old Windows updates", Desc: "Runs Microsoft's official DISM /StartComponentCleanup to remove superseded update files. Safe, but takes 5-20 minutes. Don't turn off the PC while it runs.", Admin: true, Risk: "safe", Action: "run", Button: "Clean up"},
		{ID: "hibernate-off", Group: "Big system files", Name: "Turn off hibernation", Desc: "Deletes hiberfil.sys and frees its space. You lose Hibernate and Fast Startup (boot may be a few seconds slower). Can be turned back on at any time.", Admin: true, Risk: "caution", Action: "run", Button: "Turn off", Hidden: hib < 0},
		{ID: "hibernate-on", Group: "Big system files", Name: "Turn on hibernation", Desc: "Hibernation is off. Turn it back on to restore Hibernate and Fast Startup.", Admin: true, Risk: "safe", Action: "run", Button: "Turn on", Hidden: hib >= 0},
		{ID: "schedule-on", Group: "Automation", Name: "Clean safe items every week", Desc: "Adds a Task Scheduler task that runs 'Reclaim clean --safe' every Sunday at 12:00, using this exe's current location. Only items marked Safe are cleaned.", Risk: "safe", Action: "run", Button: "Schedule", Hidden: sched},
		{ID: "schedule-off", Group: "Automation", Name: "Weekly safe cleanup is on", Desc: "A Task Scheduler task runs 'Reclaim clean --safe' every Sunday at 12:00. Results appear in History.", Risk: "safe", Action: "run", Button: "Remove schedule", Hidden: !sched},
		{ID: "cleanmgr", Group: "Windows tools", Name: "Windows Disk Cleanup", Desc: "Opens the built-in Disk Cleanup (use 'Clean up system files' there to remove Windows.old and old update installers).", Action: "open", Button: "Open"},
		{ID: "storage-sense", Group: "Windows tools", Name: "Storage Sense settings", Desc: "Let Windows empty temp files and the Recycle Bin automatically.", Action: "open", Button: "Open"},
		{ID: "apps", Group: "Windows tools", Name: "Uninstall apps", Desc: "Opens Installed apps. Sort by size to find big programs you no longer use.", Action: "open", Button: "Open"},
		{ID: "optimize", Group: "Windows tools", Name: "Optimize drives (TRIM / defrag)", Desc: "Opens Windows' drive optimizer. SSDs get TRIM, hard disks get defragmented.", Action: "open", Button: "Open"},
	}
	if hib >= 0 {
		tools[3].Detail = "hiberfil.sys uses " + human(hib)
	}
	if page >= 0 {
		tools = append(tools, Tool{ID: "pagefile", Group: "Big system files", Name: "Page file", Desc: "Virtual memory used by Windows. Leave it managed by Windows; shrinking it can cause crashes when RAM runs out.", Action: "info", Detail: "pagefile.sys uses " + human(page)})
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := range tools {
		tools[i].Status = "idle"
		if r := t.runs[tools[i].ID]; r != nil {
			tools[i].Status, tools[i].Output = r.status, r.out.String()
			tools[i].Secs = r.secs
			if r.status == "running" {
				tools[i].Secs = int(time.Since(r.start).Seconds())
			}
		}
	}
	return tools
}

func human(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n>>20)
	default:
		return fmt.Sprintf("%d KB", n>>10)
	}
}

// Run starts a tool. Only the fixed commands below can ever run.
func (t *Tools) Run(id string, admin bool) error {
	exe, _ := os.Executable()
	sd := systemDrive() + ":"
	var name string
	var args []string
	switch id {
	case "restore-point":
		name, args = "powershell", []string{"-NoProfile", "-Command", "Checkpoint-Computer -Description 'Reclaim cleanup' -RestorePointType MODIFY_SETTINGS; if($?){'Restore point created.'}"}
	case "dism-analyze":
		name, args = "dism", []string{"/Online", "/Cleanup-Image", "/AnalyzeComponentStore"}
	case "dism-cleanup":
		name, args = "dism", []string{"/Online", "/Cleanup-Image", "/StartComponentCleanup"}
	case "hibernate-off":
		name, args = "powercfg", []string{"/hibernate", "off"}
	case "hibernate-on":
		name, args = "powercfg", []string{"/hibernate", "on"}
	case "schedule-on":
		// conhost --headless runs the console exe without flashing a window
		name, args = "schtasks", []string{"/Create", "/F", "/SC", "WEEKLY", "/D", "SUN", "/ST", "12:00", "/TN", taskName, "/TR", `conhost.exe --headless "` + exe + `" clean --safe --quiet --source schedule`}
	case "schedule-off":
		name, args = "schtasks", []string{"/Delete", "/F", "/TN", taskName}
	case "cleanmgr":
		hiddenCmd("cleanmgr", "/d", sd[:1]).Start()
		return nil
	case "storage-sense":
		openShell("ms-settings:storagesense")
		return nil
	case "apps":
		openShell("ms-settings:appsfeatures")
		return nil
	case "optimize":
		hiddenCmd(filepath.Join(os.Getenv("SystemRoot"), `System32\dfrgui.exe`)).Start()
		return nil
	default:
		return errString("unknown tool")
	}
	needsAdmin := id == "restore-point" || strings.HasPrefix(id, "dism") || strings.HasPrefix(id, "hibernate")
	if needsAdmin && !admin {
		return errString("needs administrator rights: use 'Restart as admin' first")
	}
	t.mu.Lock()
	if t.runs == nil {
		t.runs = map[string]*toolRun{}
	}
	if r := t.runs[id]; r != nil && r.status == "running" {
		t.mu.Unlock()
		return errString("already running")
	}
	r := &toolRun{status: "running", out: &lockedBuf{}, start: time.Now()}
	t.runs[id] = r
	t.mu.Unlock()
	go func() {
		cmd := hiddenCmd(name, args...)
		cmd.Stdout, cmd.Stderr = r.out, r.out
		err := cmd.Run()
		t.mu.Lock()
		r.secs = int(time.Since(r.start).Seconds())
		r.status = "done"
		if err != nil {
			r.status = "error"
			r.out.Write([]byte("\n" + err.Error()))
		}
		t.mu.Unlock()
	}()
	return nil
}
