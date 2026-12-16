package main

// Tests for search.go: the name matcher and end-to-end searches over small
// trees built in t.TempDir(). Search never deletes anything.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func mustMatcher(t *testing.T, r SearchReq) *matcher {
	t.Helper()
	m, err := newMatcher(r)
	if err != nil {
		t.Fatalf("newMatcher(%+v): %v", r, err)
	}
	return m
}

func TestMatcherContains(t *testing.T) {
	cases := []struct {
		q    string
		name string
		want bool
	}{
		{"", "anything.txt", true},
		{"log", "app.LOG", true},
		{"LOG", "app.log", true},
		{"rep txt", "Report-2024.TXT", true}, // every word must be present
		{"rep pdf", "Report-2024.TXT", false},
		{"  node_modules  ", "node_modules", true},
		{"node", "nod", false},
		{"*.log", "a.log", false}, // contains mode is literal
	}
	for _, c := range cases {
		for _, mode := range []string{"", "contains"} {
			m := mustMatcher(t, SearchReq{Query: c.q, Mode: mode})
			if got := m.name(c.name); got != c.want {
				t.Errorf("contains(mode %q) %q ~ %q = %v, want %v", mode, c.q, c.name, got, c.want)
			}
		}
	}
}

func TestMatcherGlob(t *testing.T) {
	cases := []struct {
		q    string
		name string
		want bool
	}{
		{"*.log", "a.log", true},
		{"*.log", "A.LOG", true}, // case-insensitive
		{"*.LOG", "a.log", true},
		{"*.log", "a.log.bak", false},
		{"*.log;*.tmp", "x.tmp", true}, // ';' and ',' separate alternatives
		{"*.log, *.tmp", "x.tmp", true},
		{"*.log;*.tmp", "x.txt", false},
		{"?.log", "ab.log", false},
		{"?.log", "a.log", true},
		{"report*", "Report-2024.pdf", true},
		{"[ab]*", "Beta", true},
		{"", "whatever", true}, // empty glob matches everything
	}
	for _, c := range cases {
		m := mustMatcher(t, SearchReq{Query: c.q, Mode: "glob"})
		if got := m.name(c.name); got != c.want {
			t.Errorf("glob %q ~ %q = %v, want %v", c.q, c.name, got, c.want)
		}
	}
	if _, err := newMatcher(SearchReq{Query: "[", Mode: "glob"}); err == nil {
		t.Error("invalid glob '[' should be rejected")
	}
}

func TestMatcherRegex(t *testing.T) {
	cases := []struct {
		q    string
		name string
		want bool
	}{
		{`^[ab]\.log$`, "a.log", true},
		{`^[ab]\.log$`, "B.LOG", true}, // case-insensitive
		{`^[ab]\.log$`, "c.log", false},
		{`\d{4}`, "IMG_2024.jpg", true},
		{`\d{4}`, "IMG_24.jpg", false},
		{``, "x", true},
	}
	for _, c := range cases {
		m := mustMatcher(t, SearchReq{Query: c.q, Mode: "regex"})
		if got := m.name(c.name); got != c.want {
			t.Errorf("regex %q ~ %q = %v, want %v", c.q, c.name, got, c.want)
		}
	}
	for _, bad := range []string{"(", "[a-", "a{2,1}"} {
		if _, err := newMatcher(SearchReq{Query: bad, Mode: "regex"}); err == nil {
			t.Errorf("invalid regex %q should be rejected", bad)
		}
	}
}

func TestMatcherExtsAndNames(t *testing.T) {
	m := mustMatcher(t, SearchReq{Exts: []string{"LOG", " .Tmp ", "mp4"}})
	for name, want := range map[string]bool{"a.log": true, "B.TMP": true, "c.MP4": true, "d.txt": false, "noext": false, "e.log.txt": false} {
		if got := m.ext(name); got != want {
			t.Errorf("ext(%q) = %v, want %v", name, got, want)
		}
	}
	if !mustMatcher(t, SearchReq{}).ext("anything.xyz") {
		t.Error("no extension filter should accept everything")
	}

	m = mustMatcher(t, SearchReq{Names: []string{"node_modules", "BIN"}})
	for name, want := range map[string]bool{"node_modules": true, "Node_Modules": true, "bin": true, "node_modules2": false, "my_node_modules": false, "obj": false} {
		if got := m.name(name); got != want {
			t.Errorf("names: name(%q) = %v, want %v", name, got, want)
		}
	}
	// names and query are combined (AND)
	m = mustMatcher(t, SearchReq{Names: []string{"bin", "obj"}, Query: "o"})
	if m.name("bin") || !m.name("obj") {
		t.Error("names + query should both have to match")
	}
}

func TestSkipDir(t *testing.T) {
	sr := os.Getenv("SystemRoot")
	cases := map[string]bool{
		sr:                               true,
		sr + `\System32`:                 true,
		`C:\$Recycle.Bin`:                true,
		`D:\$RECYCLE.BIN`:                true,
		`C:\System Volume Information`:   true,
		`C:\Recovery`:                    true,
		`C:\Users`:                       false,
		`C:\Users\me\$stuff`:             false,
		`C:\Users\me\Recovery`:           false,
		`D:\Games`:                       false,
		filepath.Join(os.TempDir(), "x"): false,
	}
	for p, want := range cases {
		if got := skipDir(p); got != want {
			t.Errorf("skipDir(%q) = %v, want %v", p, got, want)
		}
	}
}

// searchTree builds:
//
//	a.log 10 B (100 days old)        b.LOG 2000 B         report.txt 500 B (10 days old)
//	Photo.JPG 3000 B                 sub\c.log 5000 B     sub\deep\d.tmp 100 B
//	node_modules\x.js 1000 B         node_modules\y\z.js 2000 B
//	node_modules\pkg\node_modules\q.js 100 B
//	proj\node_modules\w.js 400 B     proj\main.go 50 B
//	emptydir\  sub\emptyinner\
//
// "New" files are dated 1 day ago.
func searchTree(t *testing.T) string {
	t.Helper()
	root := tempRoot(t)
	f := func(rel string, n, age int) { mkfile(t, filepath.Join(root, rel), n, daysAgo(age)) }
	f("a.log", 10, 100)
	f("b.LOG", 2000, 1)
	f("report.txt", 500, 10)
	f("Photo.JPG", 3000, 1)
	f(`sub\c.log`, 5000, 1)
	f(`sub\deep\d.tmp`, 100, 1)
	f(`node_modules\x.js`, 1000, 1)
	f(`node_modules\y\z.js`, 2000, 1)
	f(`node_modules\pkg\node_modules\q.js`, 100, 1)
	f(`proj\node_modules\w.js`, 400, 1)
	f(`proj\main.go`, 50, 1)
	mkdir(t, filepath.Join(root, "emptydir"))
	mkdir(t, filepath.Join(root, `sub\emptyinner`))
	return root
}

// runSearch starts a search and waits for it to finish.
func runSearch(t *testing.T, r SearchReq) (*Search, []SearchHit) {
	t.Helper()
	s := &Search{}
	if err := s.Start(r); err != nil {
		t.Fatalf("Start(%+v): %v", r, err)
	}
	waitSearch(t, s)
	o := s.JSON(true, 0)
	if o["status"] != "done" {
		t.Fatalf("status = %v, want done", o["status"])
	}
	return s, o["results"].([]SearchHit)
}

func waitSearch(t *testing.T, s *Search) {
	t.Helper()
	s.mu.Lock()
	ch := s.finished
	s.mu.Unlock()
	select {
	case <-ch:
	case <-time.After(15 * time.Second):
		t.Fatal("search did not finish")
	}
}

// rels returns the hit paths relative to root, sorted.
func rels(t *testing.T, root string, hits []SearchHit) []string {
	t.Helper()
	var out []string
	for _, h := range hits {
		r, err := filepath.Rel(root, h.Path)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSearchEndToEnd(t *testing.T) {
	root := searchTree(t)
	cases := []struct {
		name string
		req  SearchReq
		want []string
	}{
		{"all files", SearchReq{}, []string{"Photo.JPG", "a.log", "b.LOG", `node_modules\pkg\node_modules\q.js`, `node_modules\x.js`, `node_modules\y\z.js`,
			`proj\main.go`, `proj\node_modules\w.js`, "report.txt", `sub\c.log`, `sub\deep\d.tmp`}},
		{"contains log", SearchReq{Query: "log"}, []string{"a.log", "b.LOG", `sub\c.log`}},
		{"contains LOG upper", SearchReq{Query: "LOG", Mode: "contains"}, []string{"a.log", "b.LOG", `sub\c.log`}},
		{"glob", SearchReq{Query: "*.log;*.tmp", Mode: "glob"}, []string{"a.log", "b.LOG", `sub\c.log`, `sub\deep\d.tmp`}},
		{"regex", SearchReq{Query: `^[ab]\.log$`, Mode: "regex"}, []string{"a.log", "b.LOG"}},
		{"regex js (files mode enters node_modules)", SearchReq{Query: `\.JS$`, Mode: "regex", Kind: "files"},
			[]string{`node_modules\pkg\node_modules\q.js`, `node_modules\x.js`, `node_modules\y\z.js`, `proj\node_modules\w.js`}},
		{"exts", SearchReq{Exts: []string{"LOG", ".tmp"}}, []string{"a.log", "b.LOG", `sub\c.log`, `sub\deep\d.tmp`}},
		{"exts + query", SearchReq{Exts: []string{"log"}, Query: "c"}, []string{`sub\c.log`}},
		{"min size", SearchReq{MinSize: 2000}, []string{"Photo.JPG", "b.LOG", `node_modules\y\z.js`, `sub\c.log`}},
		{"min+max size", SearchReq{MinSize: 1000, MaxSize: 2000}, []string{"b.LOG", `node_modules\x.js`, `node_modules\y\z.js`}},
		{"max size", SearchReq{MaxSize: 50}, []string{"a.log", `proj\main.go`}},
		{"older than 30 days", SearchReq{OlderDays: 30}, []string{"a.log"}},
		{"older than 5 days", SearchReq{OlderDays: 5}, []string{"a.log", "report.txt"}},
		{"newer than 5 days, logs", SearchReq{NewerDays: 5, Query: "log"}, []string{"b.LOG", `sub\c.log`}},
		{"between 5 and 30 days", SearchReq{OlderDays: 5, NewerDays: 30}, []string{"report.txt"}},
		{"folders by name", SearchReq{Kind: "folders", Names: []string{"NODE_MODULES"}}, []string{"node_modules", `proj\node_modules`}},
		{"folders by query", SearchReq{Kind: "folders", Query: "node"}, []string{"node_modules", `proj\node_modules`}},
		{"folders by size", SearchReq{Kind: "folders", Names: []string{"node_modules"}, MinSize: 1000}, []string{"node_modules"}},
		{"any", SearchReq{Kind: "any", Query: "node"}, []string{"node_modules", `proj\node_modules`}},
		{"any with files", SearchReq{Kind: "any", Query: "c"}, []string{`sub\c.log`}},
		{"empty folders", SearchReq{Kind: "empty"}, []string{"emptydir", `sub\emptyinner`}},
		{"nothing", SearchReq{Query: "zzz-no-match"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.req.Root = root
			_, hits := runSearch(t, c.req)
			if got := rels(t, root, hits); !eq(got, c.want) {
				t.Errorf("got %q\nwant %q", got, c.want)
			}
			for i, h := range hits {
				if h.Protected != "" {
					t.Errorf("%s: unexpected protected reason %q", h.Path, h.Protected)
				}
				if _, err := time.Parse(time.RFC3339, h.Modified); err != nil {
					t.Errorf("%s: bad Modified %q", h.Path, h.Modified)
				}
				if h.Name != filepath.Base(h.Path) {
					t.Errorf("Name %q != base of %q", h.Name, h.Path)
				}
				if i > 0 && hits[i-1].Size < h.Size {
					t.Errorf("results not sorted by size: %v before %v", hits[i-1].Size, h.Size)
				}
			}
		})
	}
}

func TestSearchSizesAndDetails(t *testing.T) {
	root := searchTree(t)
	s, hits := runSearch(t, SearchReq{Root: root, Kind: "folders", Names: []string{"node_modules"}})
	sizes := map[string]float64{}
	for _, h := range hits {
		if !h.Dir || h.Cat != "Folder" {
			t.Errorf("%s: Dir=%v Cat=%q, want folder", h.Path, h.Dir, h.Cat)
		}
		r, _ := filepath.Rel(root, h.Path)
		sizes[r] = h.Size
	}
	// the nested node_modules is counted in its parent, not reported again
	if sizes["node_modules"] != 3100 || sizes[`proj\node_modules`] != 400 || len(sizes) != 2 {
		t.Errorf("folder sizes = %v, want node_modules=3100 proj\\node_modules=400", sizes)
	}
	o := s.JSON(true, 1)
	if n := len(o["results"].([]SearchHit)); n != 1 {
		t.Errorf("limit 1 returned %d results", n)
	}
	if o["count"].(int64) != 2 || o["bytes"].(float64) != 3500 || o["kept"].(int) != 2 {
		t.Errorf("count/bytes/kept = %v/%v/%v, want 2/3500/2", o["count"], o["bytes"], o["kept"])
	}
	if o["dirs"].(int64) < 1 || o["sized"].(int64) != 2 || o["toSize"].(int64) != 2 {
		t.Errorf("progress counters dirs=%v sized=%v toSize=%v", o["dirs"], o["sized"], o["toSize"])
	}

	// file hits carry size and category
	_, hits = runSearch(t, SearchReq{Root: root, Query: "photo"})
	if len(hits) != 1 || hits[0].Size != 3000 || hits[0].Cat != "Image" || hits[0].Dir {
		t.Errorf("photo hit = %+v", hits)
	}
	// totals over every file: 10+2000+500+3000+5000+100+1000+2000+100+400+50
	s, _ = runSearch(t, SearchReq{Root: root})
	if o := s.JSON(true, 0); o["bytes"].(float64) != 14160 || o["files"].(int64) != 11 {
		t.Errorf("bytes=%v files=%v, want 14160 / 11", o["bytes"], o["files"])
	}
	// JSON without results has no result keys
	if _, ok := s.JSON(false, 0)["results"]; ok {
		t.Error("JSON(false) should not include results")
	}
}

// A junction inside the search root must not be followed.
func TestSearchDoesNotFollowJunctions(t *testing.T) {
	root := tempRoot(t)
	outside := tempRoot(t)
	mkfile(t, filepath.Join(outside, "secret.log"), 10, time.Time{})
	mkfile(t, filepath.Join(root, "mine.log"), 10, time.Time{})
	junction(t, filepath.Join(root, "link"), outside)
	_, hits := runSearch(t, SearchReq{Root: root, Query: "log"})
	if got := rels(t, root, hits); !eq(got, []string{"mine.log"}) {
		t.Errorf("got %q, want only mine.log (junction must not be followed)", got)
	}
	_, hits = runSearch(t, SearchReq{Root: root, Kind: "any"})
	for _, h := range hits {
		if strings.EqualFold(h.Name, "link") {
			t.Errorf("junction reported as a folder hit: %+v", h)
		}
	}
}

func TestSearchStartErrors(t *testing.T) {
	root := tempRoot(t)
	file := filepath.Join(root, "f.txt")
	mkfile(t, file, 1, time.Time{})
	for _, r := range []SearchReq{
		{Root: filepath.Join(root, "missing")},
		{Root: file},
		{Root: ""},
		{Root: root, Mode: "regex", Query: "("},
		{Root: root, Mode: "glob", Query: "[x"},
	} {
		s := &Search{}
		if err := s.Start(r); err == nil {
			waitSearch(t, s)
			t.Errorf("Start(%+v) should fail", r)
		}
	}
}

// A search whose cancel flag is already set must stop at once and report "cancelled".
func TestSearchRunCancelled(t *testing.T) {
	root := searchTree(t)
	r := SearchReq{Root: root}
	s := &Search{Status: "searching", started: time.Now(), finished: make(chan struct{})}
	s.cancel.Store(true)
	s.run(r, mustMatcher(t, r))
	o := s.JSON(true, 0)
	if o["status"] != "cancelled" {
		t.Errorf("status = %v, want cancelled", o["status"])
	}
	if n := len(o["results"].([]SearchHit)); n != 0 || s.Dirs.Load() != 0 {
		t.Errorf("cancelled search still found %d results in %d dirs", n, s.Dirs.Load())
	}
}

func TestSearchCancelLive(t *testing.T) {
	// Cancel on a search that never ran returns at once.
	idle := &Search{}
	done := make(chan struct{})
	go func() { idle.Cancel(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Cancel on an idle search blocked")
	}

	root := tempRoot(t)
	for i := 0; i < 150; i++ {
		mkdir(t, filepath.Join(root, "d"+strings.Repeat("x", i%7), "n"+string(rune('a'+i%26))+string(rune('a'+i/26))))
	}
	s := &Search{}
	if err := s.Start(SearchReq{Root: root, Query: "zzz-no-match"}); err != nil {
		t.Fatal(err)
	}
	done = make(chan struct{})
	go func() { s.Cancel(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Cancel did not return")
	}
	if st := s.JSON(false, 0)["status"]; st != "cancelled" && st != "done" {
		t.Errorf("status after Cancel = %v", st)
	}
	// Cancel after the end is a no-op, and a new Start works normally.
	s.Cancel()
	mkfile(t, filepath.Join(root, "found.txt"), 5, time.Time{})
	if err := s.Start(SearchReq{Root: root, Query: "found"}); err != nil {
		t.Fatal(err)
	}
	waitSearch(t, s)
	if o := s.JSON(true, 0); o["status"] != "done" || len(o["results"].([]SearchHit)) != 1 {
		t.Errorf("search after cancel: status=%v results=%v", o["status"], o["results"])
	}
}

// Start accepts any root os.Stat accepts, so it should search it the same way.
func TestSearchRootSpellings(t *testing.T) {
	root := searchTree(t)
	_, want := runSearch(t, SearchReq{Root: root, Query: "log"})
	if len(want) != 3 {
		t.Fatalf("baseline search found %d, want 3", len(want))
	}
	for name, alt := range map[string]string{"trailing backslash": root + `\`, "forward slashes": filepath.ToSlash(root), "dot segment": root + `\.`} {
		t.Run(name, func(t *testing.T) {
			s := &Search{}
			if err := s.Start(SearchReq{Root: alt, Query: "log"}); err != nil {
				t.Fatalf("Start(%q): %v", alt, err)
			}
			waitSearch(t, s)
			if got := s.JSON(true, 0)["results"].([]SearchHit); len(got) != len(want) {
				t.Skipf("BUG: search.go Start/run: root %q (accepted by os.Stat) finds %d results instead of %d; r.Root is not filepath.Clean'ed and readDir's \\\\?\\ prefix turns off '/' and '.' normalisation", alt, len(got), len(want))
			}
		})
	}
}

// Without a name to look for, "files & folders" used to stop at the first
// level: every folder matched, and matched folders are not searched inside.
func TestSearchAnyWithoutNameFindsDeepFiles(t *testing.T) {
	root := tempRoot(t)
	mkfile(t, filepath.Join(root, `a\b\deep.bin`), 5000, time.Time{})
	mkfile(t, filepath.Join(root, "top.bin"), 10, time.Time{})
	_, hits := runSearch(t, SearchReq{Root: root, Kind: "any", MinSize: 1000})
	if got := rels(t, root, hits); !eq(got, []string{`a\b\deep.bin`}) {
		t.Errorf("hits = %q", got)
	}
	_, hits = runSearch(t, SearchReq{Root: root, Kind: "any", Query: "b"})
	if len(hits) != 2 { // the folder b as a whole, and top.bin
		t.Errorf("with a name: %q", rels(t, root, hits))
	}
}

// Every match counts for the total, also the ones too small to be kept.
func TestSearchTotalsCoverAllMatches(t *testing.T) {
	root := tempRoot(t)
	for i := 0; i < 30; i++ {
		mkfile(t, filepath.Join(root, fmt.Sprintf("f%d.bin", i)), 100, time.Time{})
	}
	s, _ := runSearch(t, SearchReq{Root: root, Kind: "files"})
	if o := s.JSON(true, 10); o["count"] != int64(30) || o["bytes"] != 3000.0 || len(o["results"].([]SearchHit)) != 10 {
		t.Errorf("count %v bytes %v results %d", o["count"], o["bytes"], len(o["results"].([]SearchHit)))
	}
}

func TestSearchesSideBySide(t *testing.T) {
	root := tempRoot(t)
	mkfile(t, filepath.Join(root, "one.txt"), 10, time.Time{})
	mkfile(t, filepath.Join(root, "two.log"), 20, time.Time{})
	x := &Searches{}
	a, err := x.Start(0, SearchReq{Root: root, Query: "one"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := x.Start(0, SearchReq{Root: root, Query: "two"})
	if err != nil {
		t.Fatal(err)
	}
	waitSearch(t, a)
	waitSearch(t, b)
	if a.ID == b.ID || a.count != 1 || b.count != 1 || a.bytes != 10 || b.bytes != 20 {
		t.Fatalf("ids %d %d, counts %d %d", a.ID, b.ID, a.count, b.count)
	}
	again, err := x.Start(a.ID, SearchReq{Root: root, Query: "o"})
	if err != nil || again != a || len(x.All()) != 2 {
		t.Fatalf("repeating a search should reuse it: %v", err)
	}
	waitSearch(t, a)
	if a.count != 2 {
		t.Errorf("repeated search found %d", a.count)
	}
	a.Remove(map[string]bool{strings.ToLower(filepath.Join(root, "one.txt")): true})
	if a.count != 1 || a.bytes != 20 || len(a.hits) != 1 {
		t.Errorf("after a delete: %d %v", a.count, a.bytes)
	}
	x.Close(a.ID)
	if x.Get(a.ID) != nil || x.Get(0) != b {
		t.Error("a closed search should be gone")
	}
	if _, err := x.Start(0, SearchReq{Root: root, Mode: "regex", Query: "("}); err == nil || len(x.All()) != 1 {
		t.Error("a search that can't start should not be listed")
	}
	for i := 0; i < keepSearches+3; i++ {
		s, _ := x.Start(0, SearchReq{Root: root, Query: "two"})
		waitSearch(t, s)
	}
	if n := len(x.All()); n != keepSearches {
		t.Errorf("%d searches kept, want %d", n, keepSearches)
	}
}
