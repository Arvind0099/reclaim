// Reclaim: a fast, safe disk cleaner and space analyzer for Windows.
// Copyright (C) 2026 Reclaim contributors. Licensed under GPL-3.0-or-later.
//
// Build: go build -trimpath -ldflags "-s -w -X main.version=1.0.0" -o Reclaim.exe .
package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	version = "dev"                // set at build time
	repo    = "Arvind0099/reclaim" // GitHub owner/name, used by "Check for updates"
)

//go:embed web/index.html
var uiHTML string

type ItemState struct {
	Status string
	Size   int64
	Freed  int64
	Err    string
	Ms     int64
}

type Job struct {
	IDs     []string
	Started time.Time
	Done    bool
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
	job       *Job
	admin     bool
	demo      bool
	folder    *FolderScan
	smap      *SpaceMap
	search    *Search
	tools     *Tools
}

func newApp(demo bool) *App {
	return &App{admin: isAdmin(), demo: demo, defs: map[string]*Target{}, items: map[string]*ItemState{},
		folder: &FolderScan{Status: "idle", DupStatus: "idle"}, smap: &SpaceMap{Status: "idle"}, search: &Search{Status: "idle"}, tools: &Tools{}}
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

func (a *App) Scan() {
	a.mu.Lock()
	if a.scanning || (a.job != nil && !a.job.Done) {
		a.mu.Unlock()
		return
	}
	a.scanning = true
	a.mu.Unlock()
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
			a.setItem(t.ID, func(s *ItemState) { s.Status = "scanning" })
			t0 := time.Now()
			size := t.Size()
			ms := time.Since(t0).Milliseconds()
			a.setItem(t.ID, func(s *ItemState) { s.Size, s.Status, s.Ms = size, "ready", ms })
		}(t)
	}
	wg.Wait()
	a.mu.Lock()
	a.scanMs = time.Since(a.scanStart).Milliseconds()
	a.scanning = false
	a.mu.Unlock()
}

// Clean starts cleaning the given items. The returned job (nil if nothing
// started) closes its done channel when finished.
func (a *App) Clean(ids []string, source string) (*Job, []string) {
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

	go func() {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 6)
		for _, id := range ok {
			t := a.defs[id]
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				var before int64
				a.setItem(id, func(s *ItemState) { s.Status = "cleaning"; before = s.Size })
				after := int64(0)
				if !a.demo { // demo mode never deletes anything
					t.Clean()
					after = t.Size()
				}
				a.setItem(id, func(s *ItemState) { s.Size, s.Freed, s.Status = after, max(0, before-after), "cleaned" })
			}()
		}
		wg.Wait()
		a.mu.Lock()
		job.Done = true
		entry := HistEntry{Date: time.Now().Format(time.RFC3339), Seconds: int(time.Since(job.Started).Seconds()), Source: source}
		for _, id := range ok {
			f := float64(a.items[id].Freed)
			entry.Freed += f
			entry.Items = append(entry.Items, HistItem{Name: a.defs[id].Name, Freed: f})
		}
		a.mu.Unlock()
		if !a.demo {
			addHistory(entry)
		}
		close(job.done)
	}()
	return job, skipped
}

func (a *App) State() map[string]any {
	procs := runningProcs()
	free, total := diskSpace(systemDrive() + `:\`)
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
		canOpen := t.Bin
		for _, p := range t.Paths {
			if !canOpen && exists(p) {
				canOpen = true
			}
		}
		items = append(items, map[string]any{"id": t.ID, "cat": t.Cat, "name": t.Name, "note": t.Note, "risk": t.Risk, "admin": t.Admin,
			"size": s.Size, "status": s.Status, "freed": s.Freed, "error": s.Err, "ms": s.Ms, "running": run, "canOpen": canOpen})
	}
	var job any
	if a.job != nil {
		var freed int64
		for _, id := range a.job.IDs {
			if s := a.items[id]; s != nil {
				freed += s.Freed
			}
		}
		job = map[string]any{"active": !a.job.Done, "freed": freed, "count": len(a.job.IDs)}
	}
	return map[string]any{
		"drive": map[string]any{"letter": systemDrive(), "free": free, "total": total},
		"admin": a.admin,
		"scan":  map[string]any{"running": a.scanning || pending > 0, "done": len(a.order) - pending, "total": len(a.order), "ms": a.scanMs},
		"job":   job,
		"items": items,
	}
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

func main() {
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		os.Exit(runCLI(os.Args[1:]))
	}
	port := flag.Int("port", 8765, "port to listen on (localhost only)")
	noBrowser := flag.Bool("no-browser", false, "don't open the browser")
	demo := flag.Bool("demo", false, "screenshot mode: hide personal items and never delete")
	relaunched := flag.Bool("relaunched", false, "internal: started by 'Restart as admin'")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Usage = func() { fmt.Print(cliHelp) }
	flag.Parse()
	if *showVersion {
		fmt.Println("Reclaim", version)
		return
	}

	tok := make([]byte, 16)
	rand.Read(tok)
	token := hex.EncodeToString(tok)
	app := newApp(*demo)
	page := strings.ReplaceAll(uiHTML, "__TOKEN__", token)
	exe, _ := os.Executable()

	stop := make(chan struct{})
	var stopOnce sync.Once
	shutdown := func() { stopOnce.Do(func() { close(stop) }) }
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, v any, code int) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	fail := func(w http.ResponseWriter, err error) {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()}, 400)
	}
	readJSON := func(r *http.Request, v any) { json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8<<20)).Decode(v) }

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(page))
	})
	api := func(path string, h func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Token") != token {
				writeJSON(w, map[string]any{"error": "bad token"}, 403)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodPost {
				writeJSON(w, map[string]any{"error": "method"}, 405)
				return
			}
			h(w, r)
		})
	}

	// info, cleanup
	api("/api/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"version": version, "repo": repo, "admin": app.admin, "demo": app.demo, "dataDir": dataDir(), "exe": exe, "systemDrive": systemDrive()}, 200)
	})
	api("/api/state", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, app.State(), 200) })
	api("/api/scan", func(w http.ResponseWriter, r *http.Request) {
		go app.Scan()
		writeJSON(w, map[string]any{"ok": true}, 200)
	})
	api("/api/clean", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			IDs []string `json:"ids"`
		}
		readJSON(r, &b)
		job, skipped := app.Clean(b.IDs, "app")
		n := 0
		if job != nil {
			n = len(job.IDs)
		}
		writeJSON(w, map[string]any{"started": n, "skipped": nonNil(skipped)}, 200)
	})
	api("/api/history", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"items": loadHistory()}, 200)
	})
	api("/api/open", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ ID, Path string }
		readJSON(r, &b)
		ok := false
		if b.ID != "" {
			ok = app.openTarget(b.ID)
		} else if b.Path != "" && exists(b.Path) {
			showInExplorer(filepath.Clean(b.Path))
			ok = true
		}
		writeJSON(w, map[string]any{"ok": ok}, 200)
	})
	api("/api/drives", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"drives": listDrives(), "places": places()}, 200)
	})
	api("/api/pick", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, map[string]any{"path": pickFolder()}, 200) })

	// folder analyzer
	api("/api/folder", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		writeJSON(w, app.folder.JSON(q.Get("full") == "1", q.Get("dups") == "1"), 200)
	})
	api("/api/folder/scan", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Path string }
		readJSON(r, &b)
		if b.Path == "" {
			b.Path = downloadsFolder()
		}
		if fi, err := os.Stat(b.Path); err != nil || !fi.IsDir() {
			fail(w, errString("folder not found"))
			return
		}
		if filepath.IsAbs(b.Path) {
			b.Path = filepath.Clean(b.Path)
		}
		go app.folder.Scan(b.Path)
		writeJSON(w, map[string]any{"ok": true}, 200)
	})
	api("/api/folder/dups", func(w http.ResponseWriter, r *http.Request) {
		go app.folder.FindDups()
		writeJSON(w, map[string]any{"ok": true}, 200)
	})

	// delete (search results and folder analyzer); every path passes the guard
	api("/api/delete", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Paths     []string `json:"paths"`
			Permanent bool     `json:"permanent"`
			Within    string   `json:"within"`
			WithinAny []string `json:"withinAny"` // the Space map: inside any mapped location
		}
		readJSON(r, &b)
		if app.demo {
			fail(w, errString("demo mode never deletes"))
			return
		}
		var res []DelResult
		if len(b.WithinAny) > 0 {
			res = deleteWithinAny(b.Paths, b.Permanent, b.WithinAny)
		} else {
			res = deletePaths(b.Paths, b.Permanent, b.Within)
		}
		var gone []string
		for _, x := range res {
			if x.OK {
				gone = append(gone, x.Path)
			}
		}
		app.smap.Remove(gone) // keep the space map right without a rescan
		writeJSON(w, map[string]any{"ok": true, "results": res}, 200)
	})

	// search
	api("/api/search", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var req SearchReq
			readJSON(r, &req)
			if req.Root == "" {
				req.Root = os.Getenv("USERPROFILE")
			}
			if err := app.search.Start(req); err != nil {
				fail(w, err)
				return
			}
			writeJSON(w, map[string]any{"ok": true}, 200)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		writeJSON(w, app.search.JSON(r.URL.Query().Get("results") == "1", limit), 200)
	})
	api("/api/search/cancel", func(w http.ResponseWriter, r *http.Request) {
		go app.search.Cancel()
		writeJSON(w, map[string]any{"ok": true}, 200)
	})

	// space map
	api("/api/map/scan", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Root  string   `json:"root"`
			Roots []string `json:"roots"` // several drives or folders, mapped together
		}
		readJSON(r, &b)
		roots := b.Roots
		if len(roots) == 0 && b.Root != "" {
			roots = []string{b.Root}
		}
		if len(roots) == 0 {
			roots = []string{systemDrive() + `:\`}
		}
		if len(mapRoots(roots)) == 0 {
			fail(w, errString("none of these folders could be opened"))
			return
		}
		go app.smap.Scan(roots)
		writeJSON(w, map[string]any{"ok": true}, 200)
	})
	api("/api/map", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		writeJSON(w, app.smap.JSON(MapQuery{Path: q.Get("path"), Deep: q.Get("deep") == "1", Cat: q.Get("cat")}), 200)
	})

	// startup apps
	api("/api/startup", func(w http.ResponseWriter, r *http.Request) {
		items := listStartup()
		if app.demo { // screenshots: don't show the user's profile path
			if up := os.Getenv("USERPROFILE"); up != "" {
				for i := range items {
					items[i].Command = replaceFold(items[i].Command, up, "%USERPROFILE%")
					items[i].Path = replaceFold(items[i].Path, up, "%USERPROFILE%")
				}
			}
		}
		writeJSON(w, map[string]any{"items": items}, 200)
	})
	api("/api/startup/set", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}
		readJSON(r, &b)
		if app.demo {
			fail(w, errString("demo mode changes nothing"))
			return
		}
		if err := setStartup(b.ID, b.Enabled); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true}, 200)
	})

	// tools, settings, admin, updates
	api("/api/tools", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"tools": app.tools.list(), "admin": app.admin}, 200)
	})
	api("/api/tools/run", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ ID string }
		readJSON(r, &b)
		if app.demo {
			fail(w, errString("demo mode runs nothing"))
			return
		}
		if err := app.tools.Run(b.ID, app.admin); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true}, 200)
	})
	api("/api/settings", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, loadSettings(), 200) })
	api("/api/custom/add", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name, Path string
			Days       int
		}
		readJSON(r, &b)
		ct, err := addCustom(b.Name, b.Path, b.Days)
		if err != nil {
			fail(w, err)
			return
		}
		go app.Scan()
		writeJSON(w, map[string]any{"ok": true, "item": ct}, 200)
	})
	api("/api/custom/remove", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ ID string }
		readJSON(r, &b)
		if err := removeCustom(b.ID); err != nil {
			fail(w, err)
			return
		}
		go app.Scan()
		writeJSON(w, map[string]any{"ok": true}, 200)
	})
	api("/api/elevate", func(w http.ResponseWriter, r *http.Request) {
		if app.admin {
			fail(w, errString("already running as administrator"))
			return
		}
		if err := runElevated(exe, fmt.Sprintf("-port %d -no-browser -relaunched", *port)); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true}, 200)
		go func() { time.Sleep(300 * time.Millisecond); shutdown() }()
	})
	api("/api/update", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, checkUpdate(), 200) })
	api("/api/shutdown", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true}, 200)
		shutdown()
	})

	// Only accept requests addressed to localhost (blocks DNS-rebinding tricks).
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			http.Error(w, "Forbidden", 403)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})

	lns, err := listen(*port, *relaunched)
	if err != nil {
		fmt.Println("Could not open a local port:", err)
		fmt.Println("Press Enter to close.")
		fmt.Scanln()
		return
	}
	*port = lns[0].Addr().(*net.TCPAddr).Port
	url := fmt.Sprintf("http://localhost:%d/", *port)
	fmt.Printf("\n  Reclaim %s is running at %s\n", version, url)
	if app.admin {
		fmt.Println("  Running as administrator: Windows-wide cleanups are available.")
	} else {
		fmt.Println("  Tip: use 'Restart as admin' in the app to also clean Windows folders.")
	}
	if app.demo {
		fmt.Println("  DEMO MODE: personal items are hidden and nothing is ever deleted.")
	}
	fmt.Println("  Keep this window open while you use it. Close it to stop.")

	go app.Scan()
	if !*noBrowser {
		openShell(url)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	for _, ln := range lns {
		go srv.Serve(ln)
	}
	<-stop
	time.Sleep(300 * time.Millisecond)
	srv.Close()
	fmt.Println("  Stopped.")
}

// replaceFold replaces every case-insensitive occurrence of old in s.
func replaceFold(s, old, repl string) string {
	if old == "" {
		return s
	}
	ls, lo := strings.ToLower(s), strings.ToLower(old)
	var b strings.Builder
	for {
		i := strings.Index(ls, lo)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteString(repl)
		s, ls = s[i+len(old):], ls[i+len(old):]
	}
}

// listen opens the port on IPv4 and IPv6 loopback. A relaunched (elevated)
// instance waits for the old one to release the same port.
func listen(port int, wait bool) ([]net.Listener, error) {
	try := func(p int) ([]net.Listener, error) {
		ln4, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err != nil {
			return nil, err
		}
		lns := []net.Listener{ln4}
		if ln6, err := net.Listen("tcp", fmt.Sprintf("[::1]:%d", p)); err == nil {
			lns = append(lns, ln6)
		}
		return lns, nil
	}
	if wait {
		for i := 0; i < 50; i++ {
			if lns, err := try(port); err == nil {
				return lns, nil
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	var last error
	for p := port; p < port+10; p++ {
		lns, err := try(p)
		if err == nil {
			return lns, nil
		}
		last = err
	}
	return nil, last
}
