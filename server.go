package main

// The local web server: the page, its files and the JSON API. It listens on
// this PC only, and every API call needs the token that is written into the
// page when it is served.

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed web
var webFiles embed.FS

// The page may only load its own files and only talk to its own server.
const pageRules = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

type server struct {
	app   *App
	token string
	exe   string
	port  int
	stop  chan struct{}
	once  sync.Once
}

// pingInfo tells a second launch that this port is Reclaim. No token needed.
type pingInfo struct {
	App     string `json:"app"`
	Version string `json:"version"`
	Admin   bool   `json:"admin"`
	Demo    bool   `json:"demo"`
}

func newServer(app *App, port int) *server {
	b := make([]byte, 16)
	rand.Read(b)
	exe, _ := os.Executable()
	return &server{app: app, token: hex.EncodeToString(b), exe: exe, port: port, stop: make(chan struct{})}
}

func (s *server) shutdown() { s.once.Do(func() { close(s.stop) }) }

func writeJSON(w http.ResponseWriter, v any, code int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	writeJSON(w, map[string]any{"ok": false, "error": err.Error()}, 400)
}

type (
	obj     = map[string]any
	request = *http.Request
)

// get registers a read-only call.
func (s *server) get(mux *http.ServeMux, path string, h func(r request) any) {
	s.api(mux, "GET "+path, func(w http.ResponseWriter, r request) { writeJSON(w, h(r), 200) })
}

// post registers a call that changes something. The body is decoded into a T;
// the answer is h's result, or {"ok":true} if it has none.
func post[T any](s *server, mux *http.ServeMux, path string, h func(b T) (any, error)) {
	s.api(mux, "POST "+path, func(w http.ResponseWriter, r request) {
		var b T
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&b)
		if err != nil && !errors.Is(err, io.EOF) { // no body at all is fine
			fail(w, errString("could not read the request: "+err.Error()))
			return
		}
		v, err := h(b)
		if err != nil {
			fail(w, err)
			return
		}
		if v == nil {
			v = obj{"ok": true}
		}
		writeJSON(w, v, 200)
	})
}

func (s *server) api(mux *http.ServeMux, pattern string, h func(w http.ResponseWriter, r request)) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Token")), []byte(s.token)) != 1 {
			writeJSON(w, obj{"error": "bad token"}, 403)
			return
		}
		h(w, r)
	})
}

func (s *server) handler() http.Handler {
	app := s.app
	mux := http.NewServeMux()
	notDemo := func() error {
		if app.demo {
			return errString("demo mode changes nothing")
		}
		return nil
	}
	num := func(q url.Values, k string) int { n, _ := strconv.Atoi(q.Get(k)); return n }
	type none struct{}
	type byID struct {
		ID int `json:"id"`
	}
	log := func(e AuditEntry, err error) {
		e.Source, e.OK = "app", err == nil
		if err != nil {
			e.Error = err.Error()
		}
		audit(app.admin, e)
	}

	// page
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r request) {
		page, _ := webFiles.ReadFile("web/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, strings.ReplaceAll(string(page), "__TOKEN__", s.token))
	})
	for name, kind := range map[string]string{"core.js": "text/javascript", "files.js": "text/javascript", "app.js": "text/javascript", "app.css": "text/css"} {
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r request) {
			b, _ := webFiles.ReadFile("web/" + name)
			w.Header().Set("Content-Type", kind+"; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache") // a new version must never run with old files
			w.Write(b)
		})
	}
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r request) {
		writeJSON(w, pingInfo{"reclaim", version, app.admin, app.demo}, 200)
	})

	// info, overview, activity
	s.get(mux, "/api/info", func(r request) any {
		return obj{"version": version, "repo": repo, "admin": app.admin, "demo": app.demo, "dataDir": app.hide(dataDir()), "exe": app.hide(s.exe), "systemDrive": systemDrive()}
	})
	s.get(mux, "/api/state", func(r request) any { return app.State() })
	s.get(mux, "/api/overview", func(r request) any { return app.Overview() })
	s.get(mux, "/api/drives", func(r request) any { return obj{"drives": listDrives(), "places": places()} })
	post(s, mux, "/api/task/cancel", func(b struct{ ID string }) (any, error) {
		return obj{"ok": app.CancelTask(b.ID)}, nil
	})
	post(s, mux, "/api/smart", func(b struct{ Roots []string }) (any, error) {
		if len(b.Roots) == 0 {
			b.Roots = []string{systemDrive() + `:\`}
		}
		return nil, app.SmartScan(b.Roots)
	})

	// cleanup
	post(s, mux, "/api/scan", func(none) (any, error) { go app.Scan(); return nil, nil })
	post(s, mux, "/api/clean", func(b struct{ IDs []string }) (any, error) {
		if _, err := checkSettings(); err != nil {
			return nil, err
		}
		job, skipped := app.Clean(b.IDs, "app")
		n := 0
		if job != nil {
			n = len(job.IDs)
		}
		return obj{"started": n, "skipped": nonNil(skipped)}, nil
	})
	post(s, mux, "/api/open", func(b struct{ ID, Path string }) (any, error) {
		ok := false
		if b.ID != "" {
			ok = app.openTarget(b.ID)
		} else if filepath.IsAbs(b.Path) && exists(b.Path) {
			showInExplorer(filepath.Clean(b.Path))
			ok = true
		}
		return obj{"ok": ok}, nil
	})
	post(s, mux, "/api/pick", func(none) (any, error) { return obj{"path": pickFolder()}, nil })

	// folder analyzer: any number side by side
	s.get(mux, "/api/folders", func(r request) any {
		out := []obj{}
		for _, d := range app.folders.All() {
			out = append(out, d.JSON(false, false))
		}
		return obj{"folders": out}
	})
	s.get(mux, "/api/folder", func(r request) any {
		q := r.URL.Query()
		d := app.folders.Get(num(q, "id"))
		if d == nil {
			return obj{"status": "idle", "dup": obj{"status": "idle"}}
		}
		return d.JSON(q.Get("full") == "1", q.Get("dups") == "1")
	})
	post(s, mux, "/api/folder/scan", func(b struct {
		Path  string
		Paths []string
	}) (any, error) {
		paths := b.Paths
		if b.Path != "" {
			paths = append(paths, b.Path)
		}
		if len(paths) == 0 {
			paths = []string{downloadsFolder()}
		}
		ids := []int{}
		for _, p := range paths {
			d, err := app.folders.Start(p)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			ids = append(ids, d.ID)
		}
		return obj{"ok": true, "ids": ids}, nil
	})
	post(s, mux, "/api/folder/dups", func(b struct {
		ID  int
		Min int64
	}) (any, error) {
		d := app.folders.Get(b.ID)
		if d == nil {
			return nil, errString("analyze a folder first")
		}
		run := d.beginDups(b.Min)
		if run == nil {
			return nil, errString("this folder is still being read or compared")
		}
		go run()
		return nil, nil
	})
	post(s, mux, "/api/folder/close", func(b byID) (any, error) { app.folders.Close(b.ID); return nil, nil })

	// delete: chosen in Folders, Search or the Space map. Every path passes the guard.
	post(s, mux, "/api/delete", func(b DeleteReq) (any, error) {
		if app.demo {
			return nil, errString("demo mode never deletes")
		}
		return obj{"ok": true, "results": app.Delete(b)}, nil
	})

	post(s, mux, "/api/delete/check", func(b struct{ Paths []string }) (any, error) {
		return inspect(b.Paths, 4*time.Second), nil
	})

	// search: any number side by side
	s.get(mux, "/api/searches", func(r request) any {
		out := []obj{}
		for _, x := range app.searches.All() {
			out = append(out, x.JSON(false, 0))
		}
		return obj{"searches": out}
	})
	s.get(mux, "/api/search", func(r request) any {
		q := r.URL.Query()
		x := app.searches.Get(num(q, "id"))
		if x == nil {
			return obj{"status": "idle"}
		}
		return x.JSON(q.Get("results") == "1", num(q, "limit"))
	})
	post(s, mux, "/api/search", func(b struct {
		ID int `json:"id"`
		SearchReq
	}) (any, error) {
		if b.Root == "" && len(b.Roots) == 0 {
			b.Root = os.Getenv("USERPROFILE")
		}
		x, err := app.searches.Start(b.ID, b.SearchReq)
		if err != nil {
			return nil, err
		}
		return obj{"ok": true, "id": x.ID}, nil
	})
	post(s, mux, "/api/search/close", func(b byID) (any, error) { app.searches.Close(b.ID); return nil, nil })

	// space map
	post(s, mux, "/api/map/scan", func(b struct{ Roots []string }) (any, error) {
		if len(b.Roots) == 0 {
			b.Roots = []string{systemDrive() + `:\`}
		}
		if len(mapRoots(b.Roots)) == 0 {
			return nil, errString("none of these folders could be opened")
		}
		stop := app.smap.begin(b.Roots)
		if stop == nil {
			return nil, errString("a map is already being built")
		}
		go app.smap.scan(stop)
		return nil, nil
	})
	s.get(mux, "/api/map", func(r request) any {
		q := r.URL.Query()
		return app.smap.JSON(MapQuery{Path: q.Get("path"), Deep: q.Get("deep") == "1", Cat: q.Get("cat"), Insight: q.Get("insight"), Tree: q.Get("tree") == "1"})
	})

	// startup apps
	s.get(mux, "/api/startup", func(r request) any {
		items := listStartup()
		for i := range items {
			items[i].Command, items[i].Path = app.hide(items[i].Command), app.hide(items[i].Path)
		}
		return obj{"items": items}
	})
	post(s, mux, "/api/startup/set", func(b struct {
		ID      string
		Enabled bool
	}) (any, error) {
		if err := notDemo(); err != nil {
			return nil, err
		}
		err := setStartup(b.ID, b.Enabled)
		_, name, _ := strings.Cut(b.ID, "|")
		log(AuditEntry{Action: "startup", Target: fmt.Sprintf("%s: on=%v", name, b.Enabled)}, err)
		return nil, err
	})

	// tools and automatic cleanup
	s.get(mux, "/api/tools", func(r request) any {
		return obj{"tools": app.tools.list(), "admin": app.admin, "schedule": app.tools.sched.get()}
	})
	post(s, mux, "/api/tools/run", func(b struct{ ID string }) (any, error) {
		if err := notDemo(); err != nil {
			return nil, err
		}
		err := app.tools.Run(b.ID, app.admin)
		log(AuditEntry{Action: "tool", Target: b.ID}, err)
		return nil, err
	})
	post(s, mux, "/api/schedule", func(b Schedule) (any, error) {
		if err := notDemo(); err != nil {
			return nil, err
		}
		err := app.tools.sched.set(b)
		log(AuditEntry{Action: "schedule", Target: b.String()}, err)
		return nil, err
	})

	// history, audit log, export
	s.get(mux, "/api/history", func(r request) any {
		h := loadHistory()
		for i := range h {
			for k := range h[i].Items {
				h[i].Items[k].Name = app.hide(h[i].Items[k].Name)
			}
		}
		return obj{"items": h}
	})
	s.get(mux, "/api/audit", func(r request) any {
		list := readAudit(500, r.URL.Query().Get("q"))
		for i := range list {
			list[i].Target, list[i].User = app.hide(list[i].Target), app.hide(list[i].User)
		}
		return obj{"items": list}
	})
	s.api(mux, "GET /api/export", func(w http.ResponseWriter, r request) {
		q := r.URL.Query()
		t, err := app.export(q.Get("what"), num(q, "id"))
		if err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if q.Get("format") == "json" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="`+t.name+`.json"`)
			t.writeJSON(w)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+t.name+`.csv"`)
		t.writeCSV(w)
	})

	// settings
	s.get(mux, "/api/settings", func(r request) any { return loadSettings() })
	post(s, mux, "/api/settings/reset", func(none) (any, error) {
		if err := notDemo(); err != nil {
			return nil, err
		}
		if _, err := checkSettings(); err == nil {
			return nil, errString("the settings file is fine")
		}
		err := resetSettings()
		log(AuditEntry{Action: "reset-settings", Target: dataFile("settings.json")}, err)
		go app.Scan()
		return nil, err
	})
	post(s, mux, "/api/settings/speed", func(b struct{ Speed string }) (any, error) {
		if err := notDemo(); err != nil {
			return nil, err
		}
		return nil, setSpeed(b.Speed)
	})
	post(s, mux, "/api/settings/never", func(b struct {
		ID string
		On bool
	}) (any, error) {
		if err := notDemo(); err != nil {
			return nil, err
		}
		return nil, setNever(b.ID, b.On)
	})
	post(s, mux, "/api/settings/protect/add", func(b struct{ Path string }) (any, error) {
		if err := notDemo(); err != nil {
			return nil, err
		}
		err := addProtected(b.Path)
		if err == nil {
			log(AuditEntry{Action: "protect", Target: b.Path}, nil)
			go app.Scan()
		}
		return nil, err
	})
	post(s, mux, "/api/settings/protect/remove", func(b struct{ Path string }) (any, error) {
		if err := notDemo(); err != nil {
			return nil, err
		}
		err := removeProtected(b.Path)
		if err == nil {
			log(AuditEntry{Action: "unprotect", Target: b.Path}, nil)
			go app.Scan()
		}
		return nil, err
	})
	post(s, mux, "/api/custom/add", func(b struct {
		Name, Path string
		Days       int
	}) (any, error) {
		if err := notDemo(); err != nil {
			return nil, err
		}
		ct, err := addCustom(b.Name, b.Path, b.Days)
		if err != nil {
			return nil, err
		}
		go app.Scan()
		return obj{"ok": true, "item": ct}, nil
	})
	post(s, mux, "/api/custom/remove", func(b struct{ ID string }) (any, error) {
		if err := notDemo(); err != nil {
			return nil, err
		}
		err := removeCustom(b.ID)
		if err == nil {
			go app.Scan()
		}
		return nil, err
	})

	// the app itself
	post(s, mux, "/api/elevate", func(none) (any, error) {
		if app.admin {
			return nil, errString("already running as administrator")
		}
		if app.busy() {
			return nil, errString("wait until the running cleanup has finished")
		}
		if err := runElevated(s.exe, fmt.Sprintf("-port %d -no-browser -relaunched", s.port)); err != nil {
			return nil, err
		}
		go func() { time.Sleep(300 * time.Millisecond); s.shutdown() }()
		return nil, nil
	})
	s.get(mux, "/api/update", func(r request) any { return checkUpdate() })
	post(s, mux, "/api/shutdown", func(none) (any, error) { s.shutdown(); return nil, nil })

	// Only accept requests addressed to localhost (blocks DNS-rebinding tricks).
	return http.HandlerFunc(func(w http.ResponseWriter, r request) {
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
		w.Header().Set("Content-Security-Policy", pageRules)
		mux.ServeHTTP(w, r)
	})
}

// replaceFold replaces every case-insensitive occurrence of old in s.
func replaceFold(s, old, repl string) string {
	if old == "" {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		// compare rune by rune: changing case can change the number of bytes
		n, k := i, 0
		for k < len(old) && n < len(s) {
			a, x := utf8.DecodeRuneInString(s[n:])
			c, y := utf8.DecodeRuneInString(old[k:])
			if a != c && !strings.EqualFold(string(a), string(c)) {
				break
			}
			n, k = n+x, k+y
		}
		if k >= len(old) {
			b.WriteString(repl)
			i = n
			continue
		}
		_, x := utf8.DecodeRuneInString(s[i:])
		b.WriteString(s[i : i+x])
		i += x
	}
	return b.String()
}
