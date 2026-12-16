package main

// The app core: measures and cleans the Cleanup items, runs every other scan
// side by side, and describes it all to the page.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type ItemState struct {
	Status  string
	Size    int64
	Freed   int64
	Err     string
	Ms      int64
	CanOpen bool
}

type Job struct {
	IDs     []string
	Started time.Time
	Done    bool
	stop    atomic.Bool
	done    chan struct{}
}

type App struct {
	mu        sync.Mutex
	order     []*Target
	defs      map[string]*Target
	items     map[string]*ItemState
	scanStart time.Time
	scanMs    int64
	scanning  bool
	rescan    bool // another scan was asked for while busy
	job       *Job
	admin     bool
	demo      bool
	freed     atomic.Int64 // since Reclaim was started
	folders   *Folders
	smap      *SpaceMap
	searches  *Searches
	tools     *Tools
	smart     Smart
	deletes   []*deletion // running right now
	closing   atomic.Bool // stops permanent deletes when Reclaim is closed
}

type deletion struct {
	count     int
	permanent bool
	started   time.Time
}

// Smart remembers the last smart scan: what it covers and which folder
// analysis belongs to it.
type Smart struct {
	Started  time.Time
	Roots    []string
	FolderID int
}

func newApp(demo bool) *App {
	setScanSpeed(loadSettings().Speed)
	return &App{admin: isAdmin(), demo: demo, defs: map[string]*Target{}, items: map[string]*ItemState{},
		folders: &Folders{}, smap: &SpaceMap{Status: "idle"}, searches: &Searches{}, tools: &Tools{}}
}

func (a *App) setItem(id string, f func(s *ItemState)) {
	a.mu.Lock()
	if s := a.items[id]; s != nil {
		f(s)
	}
	a.mu.Unlock()
}

// demoHidden hides personal items when taking screenshots (-demo).
func demoHidden(id string) bool {
	for _, p := range []string{"avd-", "custom-", "ollama", "hf-", "auto-"} {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}

// guarded runs f and turns a crash into an error on the item, so one broken
// item can't take the whole app down.
func (a *App) guarded(id string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			a.setItem(id, func(s *ItemState) { s.Status, s.Err = "error", fmt.Sprint(r) })
		}
	}()
	f()
}

// Scan measures every cleanup item. While a scan or a cleanup is running it
// only notes that another scan is needed afterwards.
func (a *App) Scan() {
	a.mu.Lock()
	if a.scanning || (a.job != nil && !a.job.Done) {
		a.rescan = true
		a.mu.Unlock()
		return
	}
	a.scanning, a.rescan = true, false
	a.mu.Unlock()
	for {
		a.scanOnce()
		a.mu.Lock()
		again := a.rescan
		a.rescan = false
		if !again {
			a.scanning = false
			a.mu.Unlock()
			break
		}
		a.mu.Unlock()
	}
	if !a.demo {
		recordSpace()
	}
}

func (a *App) scanOnce() {
	all := buildTargets()
	var targets []*Target
	for _, t := range all {
		if !a.demo || !demoHidden(t.ID) {
			targets = append(targets, t)
		}
	}
	a.mu.Lock()
	a.order, a.defs, a.items = targets, map[string]*Target{}, map[string]*ItemState{}
	for _, t := range targets {
		a.defs[t.ID] = t
		a.items[t.ID] = &ItemState{Status: "queued"}
	}
	a.scanStart, a.scanMs = time.Now(), 0
	a.mu.Unlock()
	var wg sync.WaitGroup
	sem := make(chan struct{}, itemPar)
	for _, t := range targets {
		wg.Add(1)
		go func(t *Target) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			a.guarded(t.ID, func() {
				a.setItem(t.ID, func(s *ItemState) { s.Status = "scanning" })
				t0 := time.Now()
				size := t.Size()
				ms := time.Since(t0).Milliseconds()
				canOpen := t.Bin || slices.ContainsFunc(t.Paths, exists)
				a.setItem(t.ID, func(s *ItemState) { s.Size, s.Status, s.Ms, s.CanOpen = size, "ready", ms, canOpen })
			})
		}(t)
	}
	wg.Wait()
	a.mu.Lock()
	a.scanMs = time.Since(a.scanStart).Milliseconds()
	a.mu.Unlock()
}

// Clean starts cleaning the given items. The returned job (nil if nothing
// started) closes its done channel when finished. skipped lists the items that
// were not started (they need administrator rights, are marked "never clean",
// or Reclaim is busy).
func (a *App) Clean(ids []string, source string) (*Job, []string) {
	set, err := checkSettings()
	if err != nil { // which items must never be cleaned is unknown
		return nil, ids
	}
	never := set.Never
	a.mu.Lock()
	var ok, skipped []string
	if a.scanning || (a.job != nil && !a.job.Done) {
		a.mu.Unlock()
		return nil, ids
	}
	for _, id := range ids {
		t, s := a.defs[id], a.items[id]
		if t == nil || s == nil || s.Status != "ready" && s.Status != "cleaned" && s.Status != "needs-admin" {
			continue
		}
		if slices.Contains(never, id) {
			skipped = append(skipped, id)
			continue
		}
		if t.Admin && !a.admin {
			s.Status = "needs-admin"
			skipped = append(skipped, id)
			continue
		}
		s.Status, s.Freed = "queued-clean", 0
		ok = append(ok, id)
	}
	if len(ok) == 0 {
		a.mu.Unlock()
		return nil, skipped
	}
	job := &Job{IDs: ok, Started: time.Now(), done: make(chan struct{})}
	a.job = job
	a.mu.Unlock()
	go a.runJob(job, source)
	return job, skipped
}

func (a *App) runJob(job *Job, source string) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, id := range job.IDs {
		t := a.defs[id] // Scan never replaces defs while a job runs
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if job.stop.Load() {
				a.setItem(id, func(s *ItemState) { s.Status = "ready" })
				return
			}
			a.guarded(id, func() {
				var before int64
				a.setItem(id, func(s *ItemState) { s.Status = "cleaning"; before = s.Size })
				after := int64(0)
				if !a.demo { // demo mode never deletes anything
					t.Clean(&job.stop)
					after = t.Size()
				}
				freed := max(0, before-after)
				a.freed.Add(freed)
				a.setItem(id, func(s *ItemState) { s.Size, s.Freed, s.Status = after, freed, "cleaned" })
			})
		}()
	}
	wg.Wait()
	a.mu.Lock()
	entry := HistEntry{Date: time.Now().Format(time.RFC3339), Seconds: int(time.Since(job.Started).Seconds()), Source: source}
	var log []AuditEntry
	for _, id := range job.IDs {
		s, t := a.items[id], a.defs[id]
		if s.Status == "ready" { // stopped before it started
			continue
		}
		entry.Freed += float64(s.Freed)
		entry.Items = append(entry.Items, HistItem{Name: t.Name, Freed: float64(s.Freed)})
		log = append(log, AuditEntry{Source: source, Action: "clean", Target: t.Name, Size: s.Freed, OK: s.Status == "cleaned", Error: s.Err})
	}
	a.mu.Unlock()
	if !a.demo && len(entry.Items) > 0 {
		addHistory(entry)
		audit(a.admin, log...)
		recordSpace()
	}
	a.mu.Lock()
	job.Done = true
	again := a.rescan
	a.mu.Unlock()
	close(job.done)
	if again {
		a.Scan()
	}
}

// Delete removes user-chosen paths, then updates every open result, the
// history and the audit log. sizes (optional, same order as paths) are only
// used for the history.
func (a *App) Delete(r DeleteReq) []DelResult {
	t0 := time.Now()
	del := &deletion{len(r.Paths), r.Permanent, t0}
	a.mu.Lock()
	a.deletes = append(a.deletes, del)
	a.mu.Unlock()
	defer func() { // last, so that closing Reclaim waits for the history and the audit log
		a.mu.Lock()
		a.deletes = slices.DeleteFunc(a.deletes, func(x *deletion) bool { return x == del })
		a.mu.Unlock()
	}()
	res := r.run(&a.closing)
	gone := map[string]bool{}
	var paths []string
	action := "recycle"
	if r.Permanent {
		action = "delete"
	}
	entry := HistEntry{Date: t0.Format(time.RFC3339), Source: r.Source, Action: action}
	var log []AuditEntry
	var partly []string
	for i, x := range res {
		size := x.Freed
		if !r.Permanent && i < len(r.Sizes) {
			size = max(0, int64(r.Sizes[i]))
		}
		log = append(log, AuditEntry{Source: r.Source, Action: action, Target: x.Path, Size: size, OK: x.OK, Error: x.Error})
		if !x.OK {
			entry.Failed++
			if !x.Partial {
				continue
			}
			partly = append(partly, x.Path)
		} else {
			gone[strings.ToLower(x.Path)] = true
			paths = append(paths, x.Path)
		}
		entry.Freed += float64(size)
		entry.Items = append(entry.Items, HistItem{Name: x.Path, Freed: float64(size)})
	}
	audit(a.admin, log...)
	if len(entry.Items) == 0 {
		return res
	}
	if r.Permanent {
		a.freed.Add(int64(entry.Freed))
	}
	a.smap.Remove(paths)
	for _, d := range a.folders.All() {
		d.Remove(gone)
	}
	for _, s := range a.searches.All() {
		s.Remove(gone)
	}
	for _, p := range partly { // what is left has to be read again
		if a.closing.Load() {
			break
		}
		left := filesBelow(p)
		a.smap.Refresh(p)
		for _, d := range a.folders.All() {
			d.Remove(d.vanished(p, left))
		}
		for _, s := range a.searches.All() {
			s.Remove(s.vanished(p, left))
		}
	}
	slices.SortFunc(entry.Items, func(x, y HistItem) int { return int(min(1, max(-1, y.Freed-x.Freed))) })
	if n := len(entry.Items); n > 20 {
		entry.Items, entry.More = entry.Items[:20], n-20
	}
	entry.Seconds = int(time.Since(t0).Seconds())
	addHistory(entry)
	return res
}

// SmartScan measures everything at the same time: the cleanup items, a space
// map of roots, and the Downloads folder with its duplicates.
func (a *App) SmartScan(roots []string) error {
	stop := a.smap.begin(roots)
	if stop == nil {
		return errString("the space map is already being built, or the drives can't be opened")
	}
	go a.Scan()
	go a.smap.scan(stop)
	id := 0
	if d, err := a.folders.StartThen(downloadsFolder(), func(d *FolderScan) { d.FindDups(0) }); err == nil {
		id = d.ID
	}
	a.mu.Lock()
	a.smart = Smart{Started: time.Now(), Roots: roots, FolderID: id}
	a.mu.Unlock()
	return nil
}

// Task is one thing that is running right now.
type Task struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // cleanup | clean | folder | dups | search | map | tool
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"` // 0: unknown
	Elapsed int64  `json:"elapsed"`
	Cancel  bool   `json:"cancel"`
}

// Tasks lists everything that is running, for the activity panel.
func (a *App) Tasks() []Task {
	out := []Task{}
	since := func(t time.Time) int64 { return time.Since(t).Milliseconds() }
	a.mu.Lock()
	if a.scanning {
		done := 0
		for _, s := range a.items {
			if s.Status != "queued" && s.Status != "scanning" {
				done++
			}
		}
		out = append(out, Task{ID: "cleanup", Kind: "cleanup", Title: "Measuring cleanup items", Detail: fmt.Sprintf("%d of %d locations", done, len(a.order)), Done: int64(done), Total: int64(len(a.order)), Elapsed: since(a.scanStart)})
	}
	if j := a.job; j != nil && !j.Done {
		done, freed := 0, int64(0)
		for _, id := range j.IDs {
			if s := a.items[id]; s != nil && s.Status != "queued-clean" && s.Status != "cleaning" {
				done++
				freed += s.Freed
			}
		}
		title := "Cleaning"
		if j.stop.Load() {
			title = "Stopping the cleanup"
		}
		out = append(out, Task{ID: "clean", Kind: "clean", Title: title, Detail: fmt.Sprintf("%d of %d items, %s freed", done, len(j.IDs), fmtSize(freed)), Done: int64(done), Total: int64(len(j.IDs)), Elapsed: since(j.Started), Cancel: !j.stop.Load()})
	}
	for _, d := range a.deletes {
		title := "Moving %d items to the Recycle Bin"
		if d.permanent {
			title = "Deleting %d items"
		}
		out = append(out, Task{ID: "delete", Kind: "delete", Title: fmt.Sprintf(title, d.count), Elapsed: since(d.started)})
	}
	a.mu.Unlock()
	for _, d := range a.folders.All() {
		d.mu.Lock()
		if d.Status == "scanning" {
			out = append(out, Task{ID: fmt.Sprintf("folder:%d", d.ID), Kind: "folder", Title: "Analyzing " + d.Folder, Detail: fmt.Sprintf("%d files, %s", d.Done.Load(), fmtSize(d.Bytes.Load())), Elapsed: since(d.started), Cancel: true})
		}
		if d.DupStatus == "hashing" {
			out = append(out, Task{ID: fmt.Sprintf("folder:%d", d.ID), Kind: "dups", Title: "Finding duplicates in " + d.Folder, Detail: fmt.Sprintf("%s of %s compared", fmtSize(d.dupDone.Load()), fmtSize(d.dupTotal.Load())), Done: d.dupDone.Load(), Total: d.dupTotal.Load(), Elapsed: since(d.dupStarted), Cancel: true})
		}
		d.mu.Unlock()
	}
	for _, s := range a.searches.All() {
		s.mu.Lock()
		if s.Status == "searching" || s.Status == "sizing" {
			out = append(out, Task{ID: fmt.Sprintf("search:%d", s.ID), Kind: "search", Title: "Searching " + strings.Join(s.Req.Roots, ", "), Detail: fmt.Sprintf("%d matches in %d files", s.Matches.Load(), s.Files.Load()), Elapsed: since(s.started), Cancel: true})
		}
		s.mu.Unlock()
	}
	a.smap.mu.Lock()
	if a.smap.Status == "scanning" {
		out = append(out, Task{ID: "map", Kind: "map", Title: "Mapping " + strings.Join(a.smap.Roots, ", "), Detail: fmt.Sprintf("%d folders, %s", a.smap.Dirs.Load(), fmtSize(a.smap.Bytes.Load())), Elapsed: since(a.smap.Started), Cancel: true})
	}
	a.smap.mu.Unlock()
	return append(out, a.tools.running()...)
}

// busy reports whether files are being deleted right now.
func (a *App) busy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.deletes) > 0 || a.job != nil && !a.job.Done
}

// finish stops a running cleanup and permanent deletes, and waits until their
// history and audit entries are written before the app closes. Moving files to
// the Recycle Bin can't be stopped, so it gets more time.
func (a *App) finish() {
	a.closing.Store(true)
	for end := time.Now().Add(2 * time.Minute); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		a.mu.Lock()
		n := len(a.deletes)
		a.mu.Unlock()
		if n == 0 {
			break
		}
	}
	a.mu.Lock()
	job := a.job
	a.mu.Unlock()
	if job != nil {
		job.stop.Store(true)
		select {
		case <-job.done:
		case <-time.After(5 * time.Second):
		}
	}
}

// hide keeps the user's profile path out of screenshots (demo mode only).
func (a *App) hide(s string) string {
	if !a.demo {
		return s
	}
	if up := os.Getenv("USERPROFILE"); up != "" {
		s = replaceFold(s, up, "%USERPROFILE%")
	}
	if u := os.Getenv("USERNAME"); u != "" && strings.EqualFold(s, u) {
		s = "user"
	}
	return s
}

// CancelTask stops one entry of Tasks.
func (a *App) CancelTask(id string) bool {
	kind, num, _ := strings.Cut(id, ":")
	var n int
	fmt.Sscan(num, &n)
	switch kind {
	case "clean":
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.job != nil && !a.job.Done {
			a.job.stop.Store(true)
			return true
		}
	case "folder":
		if d := a.folders.Get(n); d != nil && n > 0 {
			d.Cancel()
			return true
		}
	case "search":
		if s := a.searches.Get(n); s != nil && n > 0 {
			go s.Cancel()
			return true
		}
	case "map":
		a.smap.Cancel()
		return true
	}
	return false
}

func (a *App) State() map[string]any {
	procs := runningProcs()
	free, total := diskSpace(systemDrive() + `:\`)
	tasks := a.Tasks()
	never := map[string]bool{}
	set, err := checkSettings()
	problem := ""
	if err != nil {
		problem = err.Error()
	}
	for _, id := range set.Never {
		never[id] = true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	items := []map[string]any{}
	pending := 0
	for _, t := range a.order {
		s := a.items[t.ID]
		if s.Status == "queued" || s.Status == "scanning" {
			pending++
		}
		run := []string{}
		for _, p := range t.Procs {
			if procs[strings.ToLower(p)] {
				run = append(run, p)
			}
		}
		items = append(items, map[string]any{"id": t.ID, "cat": t.Cat, "name": t.Name, "note": t.Note, "risk": t.Risk, "admin": t.Admin, "never": never[t.ID],
			"size": s.Size, "status": s.Status, "freed": s.Freed, "error": s.Err, "ms": s.Ms, "running": run, "canOpen": s.CanOpen})
	}
	var job any
	if a.job != nil {
		var freed int64
		for _, id := range a.job.IDs {
			if s := a.items[id]; s != nil {
				freed += s.Freed
			}
		}
		job = map[string]any{"active": !a.job.Done, "freed": freed, "count": len(a.job.IDs), "stopped": a.job.stop.Load()}
	}
	return map[string]any{
		"problem": problem, // why nothing can be deleted right now
		"drive":   map[string]any{"letter": systemDrive(), "free": free, "total": total},
		"admin":   a.admin,
		"scan":    map[string]any{"running": a.scanning || pending > 0, "done": len(a.order) - pending, "total": len(a.order), "ms": a.scanMs},
		"job":     job,
		"items":   items,
		"tasks":   tasks,
		"freed":   a.freed.Load(),
	}
}

// Overview is the data of the start page that is not already in State.
func (a *App) Overview() map[string]any {
	a.mu.Lock()
	sm := a.smart
	a.mu.Unlock()
	o := map[string]any{"drives": listDrives(), "trend": spaceTrend(), "map": a.smap.Summary()}
	if !sm.Started.IsZero() {
		o["smart"] = map[string]any{"started": sm.Started.Format(time.RFC3339), "roots": sm.Roots, "folder": sm.FolderID}
		if d := a.folders.Get(sm.FolderID); d != nil && sm.FolderID > 0 {
			o["downloads"] = d.JSON(false, false)
		}
	}
	var freed float64
	hist := loadHistory()
	for _, h := range hist {
		if h.Action != "recycle" { // the Recycle Bin still holds those
			freed += h.Freed
		}
	}
	o["history"] = map[string]any{"count": len(hist), "freed": freed}
	recent := nonNil(hist[:min(len(hist), 5)])
	for i := range recent {
		for k := range recent[i].Items {
			recent[i].Items[k].Name = a.hide(recent[i].Items[k].Name)
		}
	}
	o["history"].(map[string]any)["recent"] = recent
	return o
}

func (a *App) openTarget(id string) bool {
	a.mu.Lock()
	t := a.defs[id]
	a.mu.Unlock()
	if t == nil {
		return false
	}
	if t.Bin {
		showInExplorerFolder("shell:RecycleBinFolder")
		return true
	}
	for _, p := range t.Paths {
		if exists(p) {
			showInExplorer(p)
			return true
		}
	}
	return false
}

// pickFolder shows the Windows folder picker and returns the chosen path.
func pickFolder() string {
	ps := `Add-Type -AssemblyName System.Windows.Forms;` +
		`$f=New-Object System.Windows.Forms.FolderBrowserDialog;$f.Description='Choose a folder for Reclaim';$f.ShowNewFolderButton=$false;` +
		`$w=New-Object System.Windows.Forms.Form -Property @{TopMost=$true};` +
		`[Console]::OutputEncoding=[Text.Encoding]::UTF8;if($f.ShowDialog($w) -eq 'OK'){$f.SelectedPath}`
	out, err := hiddenCmd("powershell", "-NoProfile", "-STA", "-Command", ps).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// checkUpdate asks GitHub for the latest release (only when the user clicks).
func checkUpdate() map[string]any {
	c := &http.Client{Timeout: 8 * time.Second}
	req, _ := http.NewRequest("GET", "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	req.Header.Set("User-Agent", "Reclaim/"+version)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.Do(req)
	if err != nil {
		return map[string]any{"error": "could not reach GitHub"}
	}
	defer resp.Body.Close()
	var r struct {
		Tag string `json:"tag_name"`
		URL string `json:"html_url"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&r) != nil {
		return map[string]any{"error": "no release found"}
	}
	cur := strings.TrimPrefix(version, "v")
	return map[string]any{"current": version, "latest": r.Tag, "url": r.URL, "newer": cur == "dev" || versionLess(versionKey(cur), versionKey(strings.TrimPrefix(r.Tag, "v")))}
}

func places() []map[string]string {
	var out []map[string]string
	for _, n := range []string{"Downloads", "Desktop", "Documents", "Videos", "Pictures", "Music"} {
		if p := knownFolder(knownFolderGUIDs[n]); p != "" && exists(p) {
			out = append(out, map[string]string{"name": n, "path": p})
		}
	}
	out = append(out, map[string]string{"name": "User folder", "path": os.Getenv("USERPROFILE")})
	if od := os.Getenv("OneDrive"); od != "" && exists(od) {
		out = append(out, map[string]string{"name": "OneDrive", "path": od})
	}
	return out
}
