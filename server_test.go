package main

// Tests for the API, the app core and everything behind it. All files are in
// temp folders and all settings go to a temp data folder.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testAPI struct {
	t   *testing.T
	s   *server
	app *App
	h   http.Handler
}

func newTestAPI(t *testing.T, demo bool) *testAPI {
	useTempData(t)
	app := newApp(demo)
	s := newServer(app, 1)
	return &testAPI{t, s, app, s.handler()}
}

// call sends a request with the token and decodes the answer.
func (a *testAPI) call(method, path string, body any) (int, map[string]any) {
	a.t.Helper()
	var b bytes.Buffer
	if s, ok := body.(string); ok {
		b.WriteString(s)
	} else if body != nil {
		json.NewEncoder(&b).Encode(body)
	}
	r := httptest.NewRequest(method, "http://localhost"+path, &b)
	r.Header.Set("X-Token", a.s.token)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (a *testAPI) ok(method, path string, body any) map[string]any {
	a.t.Helper()
	code, out := a.call(method, path, body)
	if code != 200 {
		a.t.Fatalf("%s %s: %d %v", method, path, code, out)
	}
	return out
}

func (a *testAPI) wait(what string, done func() bool) {
	a.t.Helper()
	for i := 0; i < 500; i++ {
		if done() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.t.Fatal("timed out: " + what)
}

func TestServerGate(t *testing.T) {
	a := newTestAPI(t, false)
	req := func(method, path, host, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://"+host+path, nil)
		if token != "" {
			r.Header.Set("X-Token", token)
		}
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w
	}
	for _, c := range []struct {
		method, path, host, token string
		want                      int
	}{
		{"GET", "/api/info", "localhost", "", 403},
		{"GET", "/api/info", "localhost", "wrong", 403},
		{"GET", "/api/info", "localhost", a.s.token, 200},
		{"GET", "/api/info", "127.0.0.1:8765", a.s.token, 200},
		{"GET", "/api/info", "[::1]:8765", a.s.token, 200},
		{"GET", "/api/info", "evil.example", a.s.token, 403}, // DNS rebinding
		{"GET", "/", "evil.example", "", 403},
		{"GET", "/api/clean", "localhost", a.s.token, 405}, // changes need POST
		{"GET", "/api/shutdown", "localhost", a.s.token, 405},
		{"POST", "/api/delete", "localhost", "", 403},
		{"GET", "/nothing", "localhost", "", 404},
		{"GET", "/web/index.html", "localhost", "", 404},
		{"GET", "/ping", "localhost", "", 200},
	} {
		if w := req(c.method, c.path, c.host, c.token); w.Code != c.want {
			t.Errorf("%s %s host=%s token=%v: %d, want %d", c.method, c.path, c.host, c.token != "", w.Code, c.want)
		}
	}
	w := req("GET", "/", "localhost", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), a.s.token) || strings.Contains(w.Body.String(), "__TOKEN__") {
		t.Error("the page should carry the token")
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self';") || !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("page rules: %q", csp)
	}
	for _, f := range []string{"/core.js", "/files.js", "/app.js", "/app.css"} {
		if w := req("GET", f, "localhost", ""); w.Code != 200 || w.Body.Len() < 1000 || strings.Contains(w.Body.String(), a.s.token) {
			t.Errorf("%s: %d, %d bytes", f, w.Code, w.Body.Len())
		}
	}
}

func TestBrokenRequestsAreRefused(t *testing.T) {
	a := newTestAPI(t, false)
	root := tempRoot(t)
	f := filepath.Join(root, "keep.txt")
	mkfile(t, f, 1, time.Time{})
	for _, body := range []string{"{", `{"paths":"x"}`, `[1]`} {
		if code, out := a.call("POST", "/api/delete", body); code != 400 || out["error"] == nil {
			t.Errorf("body %q: %d %v, want 400", body, code, out)
		}
	}
	if code, _ := a.call("POST", "/api/folder/scan", map[string]any{"path": "relative"}); code != 400 {
		t.Errorf("a relative folder: %d", code)
	}
	if code, _ := a.call("POST", "/api/folder/dups", map[string]any{"id": 7}); code != 400 {
		t.Errorf("duplicates of an unknown analysis: %d", code)
	}
	if code, _ := a.call("GET", "/api/export?what=nothing", nil); code != 400 {
		t.Errorf("unknown export: %d", code)
	}
	mustExist(t, f)
}

func TestDemoModeChangesNothing(t *testing.T) {
	a := newTestAPI(t, true)
	root := tempRoot(t)
	f := filepath.Join(root, "keep.txt")
	mkfile(t, f, 1, time.Time{})
	for path, body := range map[string]any{
		"/api/delete":               map[string]any{"paths": []string{f}, "permanent": true},
		"/api/startup/set":          map[string]any{"id": "0|x", "enabled": false},
		"/api/tools/run":            map[string]any{"id": "hibernate-off"},
		"/api/schedule":             map[string]any{"on": true, "every": "daily", "time": "12:00"},
		"/api/settings/speed":       map[string]any{"speed": "max"},
		"/api/settings/never":       map[string]any{"id": "x", "on": true},
		"/api/settings/protect/add": map[string]any{"path": root},
		"/api/custom/add":           map[string]any{"path": root},
	} {
		if code, _ := a.call("POST", path, body); code != 400 {
			t.Errorf("%s in demo mode: %d, want 400", path, code)
		}
	}
	mustExist(t, f)
	if exists(dataFile("settings.json")) || exists(dataFile(auditFile)) {
		t.Error("demo mode wrote files")
	}
}

// A delete updates every open result, the history and the audit log.
func TestDeleteUpdatesEverything(t *testing.T) {
	a := newTestAPI(t, false)
	root := tempRoot(t)
	p := func(n string) string { return filepath.Join(root, n) }
	mkfile(t, p(`old\a.log`), 300, time.Time{})
	mkfile(t, p(`old\b.log`), 200, time.Time{})
	mkfile(t, p("stay.log"), 100, time.Time{})

	id := int(a.ok("POST", "/api/folder/scan", map[string]any{"path": root})["ids"].([]any)[0].(float64))
	sid := int(a.ok("POST", "/api/search", map[string]any{"roots": []string{root}, "query": ".log", "kind": "files"})["id"].(float64))
	a.ok("POST", "/api/map/scan", map[string]any{"roots": []string{root}})
	a.wait("scans", func() bool { return len(a.app.Tasks()) == 0 })

	mustBeTemp(t, root, p("old"))
	out := a.ok("POST", "/api/delete", map[string]any{"paths": []string{p("old"), p("missing")}, "sizes": []int{500, 9}, "permanent": true, "within": root, "source": "folders"})
	res := out["results"].([]any)
	if res[0].(map[string]any)["ok"] != true || res[1].(map[string]any)["ok"] != false {
		t.Fatalf("results = %v", res)
	}
	mustNotExist(t, p("old"))
	mustExist(t, p("stay.log"))

	if f := a.ok("GET", fmt.Sprintf("/api/folder?id=%d&full=1", id), nil); f["total"] != 100.0 || f["count"] != 1.0 {
		t.Errorf("folder after delete: total %v count %v", f["total"], f["count"])
	}
	if s := a.ok("GET", fmt.Sprintf("/api/search?id=%d&results=1", sid), nil); s["count"] != 1.0 || s["bytes"] != 100.0 {
		t.Errorf("search after delete: count %v bytes %v", s["count"], s["bytes"])
	}
	if m := a.ok("GET", "/api/map", nil); m["node"].(map[string]any)["total"] != 100.0 {
		t.Errorf("map after delete: %v", m["node"])
	}
	h := loadHistory()
	if len(h) != 1 || h[0].Freed != 500 || h[0].Failed != 1 || h[0].Source != "folders" || h[0].Action != "delete" {
		t.Errorf("history = %+v", h)
	}
	log := readAudit(0, "")
	if len(log) != 2 || log[0].OK || !log[1].OK || log[1].Target != p("old") || log[1].Action != "delete" {
		t.Errorf("audit = %+v", log)
	}
	if st := a.ok("GET", "/api/state", nil); st["freed"] != 500.0 {
		t.Errorf("freed this session = %v", st["freed"])
	}
}

// A folder listed as empty may have been filled since the scan.
func TestEmptyFolderIsCheckedAgain(t *testing.T) {
	useTempData(t)
	root := tempRoot(t)
	p := func(n string) string { return filepath.Join(root, n) }
	mkdir(t, p(`empty\deeper`))
	mkdir(t, p("filled"))
	mkfile(t, p(`filled\sub\new.txt`), 1, time.Time{})
	if hasContent(p("empty")) || !hasContent(p("filled")) || !hasContent(p("missing")) {
		t.Fatal("hasContent is wrong")
	}
	paths := []string{p("empty"), p("filled")}
	mustBeTemp(t, root, paths...)
	res := DeleteReq{Paths: paths, Empty: paths, Permanent: true, Within: root}.run(nil)
	if !res[0].OK || res[1].OK || res[1].Path != p("filled") || !strings.Contains(res[1].Error, "no longer empty") {
		t.Errorf("results = %+v", res)
	}
	mustExist(t, p(`filled\sub\new.txt`))
}

// testJob is an app with made-up items in a temp folder.
func testJob(t *testing.T, n int) (*App, string, []string) {
	useTempData(t)
	root := tempRoot(t)
	a := newApp(false)
	var ids []string
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("item-%d", i)
		dir := filepath.Join(root, id)
		mkfile(t, filepath.Join(dir, "x.bin"), 1000, time.Time{})
		mustBeTemp(t, root, dir)
		x := &Target{ID: id, Name: "Item " + id, Risk: "safe", Paths: []string{dir}}
		a.order = append(a.order, x)
		a.defs[id] = x
		a.items[id] = &ItemState{Status: "ready", Size: 1000}
		ids = append(ids, id)
	}
	return a, root, ids
}

func TestCleanJob(t *testing.T) {
	a, root, ids := testJob(t, 3)
	a.defs["item-2"].Admin, a.admin = true, false
	job, skipped := a.Clean(append(ids, "unknown"), "app")
	if job == nil || !eq(skipped, []string{"item-2"}) {
		t.Fatalf("job %v, skipped %v", job, skipped)
	}
	<-job.done
	mustNotExist(t, filepath.Join(root, `item-0\x.bin`))
	mustExist(t, filepath.Join(root, "item-0"))
	mustExist(t, filepath.Join(root, `item-2\x.bin`))
	if a.freed.Load() != 2000 || a.items["item-1"].Freed != 1000 || a.items["item-1"].Status != "cleaned" {
		t.Errorf("freed %d, item %+v", a.freed.Load(), a.items["item-1"])
	}
	if err := setNever("item-0", true); err != nil {
		t.Fatal(err)
	}
	if job, skipped := a.Clean([]string{"item-0"}, "app"); job != nil || !eq(skipped, []string{"item-0"}) {
		t.Error("an item marked 'never clean' was cleaned")
	}
	if h := loadHistory(); len(h) != 1 || h[0].Freed != 2000 || len(h[0].Items) != 2 {
		t.Errorf("history = %+v", h)
	}
	if n := len(readAudit(0, "clean")); n != 2 {
		t.Errorf("%d audit entries, want 2", n)
	}
	if len(spaceTrend()) == 0 {
		t.Error("free space was not recorded")
	}
}

func TestStoppedJobLeavesTheRest(t *testing.T) {
	a, root, ids := testJob(t, 3)
	job := &Job{IDs: ids, Started: time.Now(), done: make(chan struct{})}
	a.job = job
	if !a.CancelTask("clean") {
		t.Fatal("a running job should be cancellable")
	}
	a.runJob(job, "app")
	for _, id := range ids {
		mustExist(t, filepath.Join(root, id, "x.bin"))
		if a.items[id].Status != "ready" {
			t.Errorf("%s is %q, want ready", id, a.items[id].Status)
		}
	}
	if len(loadHistory()) != 0 {
		t.Error("nothing was cleaned, so nothing belongs in the history")
	}
	if a.CancelTask("clean") {
		t.Error("the job is finished")
	}
}

// A broken item must not take the app down or block the others.
func TestCrashInOneItem(t *testing.T) {
	a, _, ids := testJob(t, 1)
	a.guarded(ids[0], func() { panic("boom") })
	if s := a.items[ids[0]]; s.Status != "error" || s.Err != "boom" {
		t.Errorf("item = %+v", s)
	}
}

// A scan asked for during a cleanup used to be forgotten.
func TestScanDuringJobIsRemembered(t *testing.T) {
	fakeProfile(t)
	a := newApp(false)
	a.job = &Job{done: make(chan struct{})}
	a.Scan() // returns at once
	if !a.rescan || len(a.order) != 0 {
		t.Fatalf("rescan %v, %d items", a.rescan, len(a.order))
	}
	a.runJob(a.job, "app")
	if a.rescan || len(a.order) == 0 || a.scanning {
		t.Errorf("after the job: rescan %v, %d items", a.rescan, len(a.order))
	}
}

func TestSmartScanRunsEverything(t *testing.T) {
	fakeProfile(t)
	root := tempRoot(t)
	mkfile(t, filepath.Join(root, "a.txt"), 100, time.Time{})
	a := newApp(false)
	if err := a.SmartScan([]string{filepath.Join(root, "missing")}); err == nil {
		t.Error("a missing folder should be refused")
	}
	if err := a.SmartScan([]string{root}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3000 && len(a.Tasks()) > 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	o := a.Overview()
	if o["smart"] == nil || o["map"].(map[string]any)["total"] != int64(100) {
		t.Errorf("overview = %v", o["map"])
	}
}

func TestSettingsAPI(t *testing.T) {
	a := newTestAPI(t, false)
	root := tempRoot(t)
	safe := filepath.Join(root, "safe")
	mkfile(t, filepath.Join(safe, "x"), 1, time.Time{})
	if err := addProtected(safe); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{safe, filepath.Join(safe, "x"), root} { // itself, inside, and around it
		mustBeTemp(t, filepath.Dir(root), p)
		if res := deletePaths([]string{p}, true, ""); res[0].OK || res[0].Error == "" {
			t.Errorf("%s was deleted although it is protected", p)
		}
	}
	mustExist(t, filepath.Join(safe, "x"))
	a.ok("POST", "/api/settings/never", map[string]any{"id": "dev-npm", "on": true})
	a.ok("POST", "/api/settings/speed", map[string]any{"speed": "gentle"})
	defer setScanSpeed("balanced")
	s := a.ok("GET", "/api/settings", nil)
	if s["speed"] != "gentle" || len(s["never"].([]any)) != 1 || len(s["protect"].([]any)) != 1 {
		t.Errorf("settings = %v", s)
	}
	if code, _ := a.call("POST", "/api/settings/speed", map[string]any{"speed": "warp"}); code != 400 {
		t.Error("an unknown speed should be refused")
	}
	if err := removeProtected(safe); err != nil {
		t.Fatal(err)
	}
	if res := deletePaths([]string{filepath.Join(safe, "x")}, true, root); !res[0].OK {
		t.Errorf("after removing the protection: %+v", res)
	}
}

func TestReplaceFold(t *testing.T) {
	for _, c := range [][4]string{
		{`C:\Users\Me\a c:\users\me\b`, `C:\USERS\ME`, "%U%", `%U%\a %U%\b`},
		{"İİx", "x", "y", "İİy"}, // lower case is longer than upper case here
		{"aaa", "aa", "b", "ba"},
		{"abc", "", "x", "abc"},
		{"ab", "abc", "x", "ab"},
		{"Straße", "SSE", "x", "Straße"},
	} {
		if got := replaceFold(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("replaceFold(%q, %q) = %q, want %q", c[0], c[1], got, c[3])
		}
	}
}

func TestSecondLaunchFindsTheFirst(t *testing.T) {
	a := newTestAPI(t, false)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: a.h}
	go srv.Serve(ln)
	defer srv.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	a.app.admin = false
	if !sameInstance(port, false) {
		t.Error("the running instance should be used")
	}
	if sameInstance(port, true) {
		t.Error("an elevated launch must not end up in an app without rights")
	}
	if _, running, _ := listen(port, false, func(p int) bool { return sameInstance(p, false) }); running != port {
		t.Errorf("listen found %d, want %d", running, port)
	}
	lns, running, err := listen(port, false, nil)
	if err != nil || running != 0 || lns[0].Addr().(*net.TCPAddr).Port == port {
		t.Errorf("without reuse the next free port should be used: %v %d", err, running)
	}
	for _, l := range lns {
		l.Close()
	}
}

func TestExport(t *testing.T) {
	a := newTestAPI(t, false)
	root := tempRoot(t)
	mkfile(t, filepath.Join(root, "=cmd,x.txt"), 10, time.Time{})
	id := int(a.ok("POST", "/api/folder/scan", map[string]any{"path": root})["ids"].([]any)[0].(float64))
	a.wait("scan", func() bool { return len(a.app.Tasks()) == 0 })
	tab, err := a.app.export("folder", id)
	if err != nil || len(tab.rows) != 1 {
		t.Fatalf("export: %v %+v", err, tab)
	}
	var b bytes.Buffer
	tab.writeCSV(&b)
	if s := b.String(); !strings.HasPrefix(s, "\xef\xbb\xbfpath,size,modified,type\r\n\"") || !strings.Contains(s, `=cmd,x.txt",10,`) {
		t.Errorf("csv = %q", s)
	}
	for in, want := range map[string]string{"=1+1": "'=1+1", "@x": "'@x", "-a": "'-a", "+1": "'+1", `C:\x`: `C:\x`, "": ""} {
		if got := csvCell(in); got != want {
			t.Errorf("csvCell(%q) = %q, want %q", in, got, want)
		}
	}
	if csvCell(float64(1<<40)) != "1099511627776" || csvCell(true) != "true" {
		t.Error("numbers must be written in full")
	}
	for _, what := range []string{"cleanup", "dups", "insights", "history", "audit"} {
		if _, err := a.app.export(what, id); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := a.app.export("search", 0); err == nil {
		t.Error("no search is open")
	}
}

func TestAudit(t *testing.T) {
	useTempData(t)
	audit(true, AuditEntry{Action: "delete", Target: `C:\one`, OK: true}, AuditEntry{Action: "delete", Target: `C:\two`, Error: "in use"})
	audit(false, AuditEntry{Action: "clean", Target: "Three", OK: true})
	all := readAudit(0, "")
	if len(all) != 3 || all[0].Target != "Three" || all[0].Admin || !all[2].Admin || all[0].Time == "" {
		t.Fatalf("audit = %+v", all)
	}
	if got := readAudit(1, ""); len(got) != 1 || got[0].Target != "Three" {
		t.Errorf("limit: %+v", got)
	}
	if got := readAudit(0, "IN USE"); len(got) != 1 || got[0].Target != `C:\two` {
		t.Errorf("filter: %+v", got)
	}
	// a full file is put aside and still read
	f, _ := os.OpenFile(dataFile(auditFile), os.O_APPEND|os.O_WRONLY, 0)
	f.Write(bytes.Repeat([]byte("\n"), auditMax))
	f.Close()
	audit(false, AuditEntry{Action: "clean", Target: "Four", OK: true})
	if !exists(dataFile(auditOld)) || len(readAudit(0, "")) != 4 {
		t.Errorf("after rotation: %d entries", len(readAudit(0, "")))
	}
}

func TestSpaceHistory(t *testing.T) {
	useTempData(t)
	addSpace("2026-01-01", []Drive{{Letter: "C", Free: 10, Total: 100}})
	addSpace("2026-01-01", []Drive{{Letter: "C", Free: 20, Total: 100}, {Letter: "D", Free: 5, Total: 50}})
	addSpace("2026-01-02", []Drive{{Letter: "C", Free: 30, Total: 100}})
	h := spaceTrend()
	if len(h["C"]) != 2 || h["C"][0].Free != 20 || h["C"][1].Free != 30 || len(h["D"]) != 1 {
		t.Errorf("trend = %+v", h)
	}
}
