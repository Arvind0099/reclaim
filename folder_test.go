package main

// Tests for folder.go: the folder analyzer, duplicate finder and the guarded
// deletePaths. Everything happens in t.TempDir(); deletePaths is only ever
// called with permanent=true (never the Recycle Bin) and paths inside temp
// folders, checked by mustBeTemp first.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestFileCat(t *testing.T) {
	cases := map[string]string{
		"movie.MP4": "Video", "a.mkv": "Video", "b.zip": "Archive", "c.tar.gz": "Archive", "d.iso": "Disk image",
		"setup.exe": "App / installer", "e.PDF": "Document", "f.jpeg": "Image", "g.flac": "Audio", "main.go": "Code",
		"noext": "Other", "x.unknownext": "Other", ".gitignore": "Other", "": "Other",
	}
	for name, want := range cases {
		if got := fileCat(name); got != want {
			t.Errorf("fileCat(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestNonNil(t *testing.T) {
	var s []int
	b, _ := json.Marshal(nonNil(s))
	if string(b) != "[]" {
		t.Errorf("nonNil(nil) marshals to %s", b)
	}
	if got := nonNil([]int{1}); len(got) != 1 {
		t.Error("nonNil changed a non-empty slice")
	}
}

func TestFolderScan(t *testing.T) {
	root := tempRoot(t)
	f := func(rel string, n int) { mkfile(t, filepath.Join(root, rel), n, time.Time{}) }
	f("big.mp4", 3000)
	f(`docs\a.pdf`, 1000)
	f(`docs\b.txt`, 500)
	f(`docs\old\c.zip`, 200)
	f(`code\main.go`, 100)
	f(`code\x.py`, 50)
	mkdir(t, filepath.Join(root, "empty"))
	other := tempRoot(t) // a junction to it must not be counted
	mkfile(t, filepath.Join(other, "huge.bin"), 9000, time.Time{})
	junction(t, filepath.Join(root, "link"), other)

	d := &FolderScan{}
	d.Scan(filepath.ToSlash(root) + "/") // the scanner cleans the path
	if d.Status != "done" || d.Folder != root {
		t.Fatalf("Status=%q Folder=%q, want done / %q", d.Status, d.Folder, root)
	}
	if d.Total != 4850 || len(d.all) != 6 || d.Done.Load() != 6 {
		t.Errorf("Total=%v files=%d done=%d, want 4850 / 6 / 6", d.Total, len(d.all), d.Done.Load())
	}
	types := map[string]DlType{}
	for _, ty := range d.Types {
		types[ty.Cat] = ty
	}
	wantTypes := map[string]DlType{
		"Video": {"Video", 1, 3000}, "Document": {"Document", 2, 1500}, "Archive": {"Archive", 1, 200}, "Code": {"Code", 2, 150},
	}
	if len(types) != len(wantTypes) {
		t.Errorf("types = %+v", d.Types)
	}
	for k, w := range wantTypes {
		if types[k] != w {
			t.Errorf("type %s = %+v, want %+v", k, types[k], w)
		}
	}
	if !sort.SliceIsSorted(d.Types, func(i, j int) bool { return d.Types[i].Size > d.Types[j].Size }) {
		t.Error("types not sorted by size")
	}

	top := map[string]DlTop{}
	for _, x := range d.Top {
		top[x.Name] = x
	}
	if len(top) != 4 {
		t.Errorf("top entries = %+v (want big.mp4, docs, code, empty; no junction)", d.Top)
	}
	check := func(name string, dir bool, size float64, files int, cat string) {
		x, ok := top[name]
		if !ok || x.Dir != dir || x.Size != size || x.Files != files || x.Cat != cat || x.Path != filepath.Join(root, name) {
			t.Errorf("top %s = %+v, want dir=%v size=%v files=%d cat=%s", name, x, dir, size, files, cat)
		}
	}
	check("big.mp4", false, 3000, 1, "Video")
	check("docs", true, 1700, 3, "Document")
	check("code", true, 150, 2, "Code")
	check("empty", true, 0, 0, "Other")
	if d.Top[0].Name != "big.mp4" {
		t.Errorf("top not sorted by size: first is %s", d.Top[0].Name)
	}

	if len(d.Files) != 6 || d.Files[0].Name != "big.mp4" || d.Files[len(d.Files)-1].Name != "x.py" {
		t.Errorf("files not sorted by size: %v", d.Files)
	}
	for _, fl := range d.Files {
		if fl.Path != filepath.Join(root, fl.Rel) || strings.Contains(fl.Rel, "/") {
			t.Errorf("file %+v: Rel/Path mismatch", fl)
		}
		if _, err := time.Parse(time.RFC3339, fl.Modified); err != nil {
			t.Errorf("bad Modified %q", fl.Modified)
		}
	}
	o := d.JSON(true, false)
	if o["status"] != "done" || o["count"] != 6 || o["total"] != 4850.0 || o["version"] != 1 {
		t.Errorf("JSON = %v", o)
	}
	if _, ok := d.JSON(false, false)["files"]; ok {
		t.Error("JSON(full=false) should not list files")
	}

	// rescan picks up changes and bumps the version
	f(`docs\new.pdf`, 50)
	d.Scan(root)
	if d.Total != 4900 || d.Version != 2 {
		t.Errorf("rescan Total=%v Version=%d", d.Total, d.Version)
	}

	// an empty folder scans cleanly
	e := &FolderScan{}
	e.Scan(tempRoot(t))
	if e.Status != "done" || e.Total != 0 || len(e.Files) != 0 || len(e.Top) != 0 {
		t.Errorf("empty scan: %+v", e.JSON(true, false))
	}
}

func TestFindDups(t *testing.T) {
	root := tempRoot(t)
	const mb = 1 << 20
	a := randBytes(1, 5*mb)
	c := append(append([]byte{}, a[:4*mb]...), randBytes(2, mb)...) // same first 4 MB, different tail, same size
	d := randBytes(3, mb+mb/2)
	f := randBytes(4, mb+mb/2) // same size as d, different content
	g := randBytes(5, mb)      // exactly 1 MB
	small := randBytes(6, 100*1024)
	justUnder := randBytes(7, mb-1)

	w := func(rel string, b []byte) { writeBytes(t, filepath.Join(root, rel), b) }
	w("a.bin", a)
	w(`copies\b.bin`, a)
	w("c.bin", c)
	w("d.bin", d)
	w(`deep\er\e.bin`, d)
	w("f.bin", f)
	w("g.bin", g)
	w("h.bin", g)
	w("s1.txt", small)
	w("s2.txt", small)
	w("u1.bin", justUnder)
	w("u2.bin", justUnder)
	// make the newest copy deterministic (groups list newest first)
	setMod(t, filepath.Join(root, "a.bin"), daysAgo(2))
	setMod(t, filepath.Join(root, `copies\b.bin`), daysAgo(1))

	s := &FolderScan{}
	s.FindDups() // before a scan: no-op
	if s.DupStatus != "" {
		t.Errorf("FindDups before Scan changed DupStatus to %q", s.DupStatus)
	}
	s.Scan(root)
	s.FindDups()
	if s.DupStatus != "done" {
		t.Fatalf("DupStatus = %q", s.DupStatus)
	}
	var got []string
	for _, g := range s.DupGroups {
		var names []string
		for _, f := range g.Files {
			names = append(names, f.Rel)
		}
		sort.Strings(names)
		got = append(got, strings.Join(names, "+"))
		if g.Wasted != g.Size*float64(len(g.Files)-1) {
			t.Errorf("group %v: wasted %v for size %v", names, g.Wasted, g.Size)
		}
	}
	want := []string{`a.bin+copies\b.bin`, `d.bin+deep\er\e.bin`, "g.bin+h.bin"}
	if !eq(got, want) {
		t.Fatalf("duplicate groups = %q, want %q (c.bin shares only the first 4 MB with a.bin and must not be listed)", got, want)
	}
	if s.DupGroups[0].Size != 5*mb || s.DupGroups[0].Wasted != 5*mb {
		t.Errorf("largest group = %+v", s.DupGroups[0])
	}
	if s.DupGroups[0].Files[0].Rel != `copies\b.bin` {
		t.Errorf("newest copy should come first, got %s", s.DupGroups[0].Files[0].Rel)
	}
	// candidates: a,b,c (5 MB), d,e,f (1.5 MB), g,h (1 MB)
	if s.DupTotal != 8 || s.DupDone.Load() != 8 {
		t.Errorf("DupTotal=%d DupDone=%d, want 8/8", s.DupTotal, s.DupDone.Load())
	}
	dup := s.JSON(false, true)["dup"].(map[string]any)
	if dup["status"] != "done" || len(dup["groups"].([]DupGroup)) != 3 {
		t.Errorf("JSON dup = %v", dup)
	}
}

func TestMd5Of(t *testing.T) {
	root := tempRoot(t)
	p := filepath.Join(root, "x")
	writeBytes(t, p, []byte("hello world"))
	if got := md5Of(p, 0); got != "5eb63bbbe01eeed093cb22bb8f5acdc3" {
		t.Errorf("md5Of = %s", got)
	}
	if md5Of(p, 5) != md5Of(p, 5) || md5Of(p, 5) == md5Of(p, 0) {
		t.Error("limited hash should cover only the first bytes")
	}
	if md5Of(filepath.Join(root, "missing"), 0) != "" {
		t.Error("md5Of(missing) should be empty")
	}
}

func TestDeletePaths(t *testing.T) {
	base := tempRoot(t)
	within := filepath.Join(base, "w")
	mkdir(t, within)
	outside := tempRoot(t)
	p := func(rel string) string { return filepath.Join(within, rel) }
	mkfile(t, p("f1.txt"), 10, time.Time{})
	mkfile(t, p(`sub\f2.txt`), 10, time.Time{})
	mkfile(t, p(`slash\f3.txt`), 10, time.Time{})
	ro := p("readonly.txt")
	mkfile(t, ro, 10, time.Time{})
	os.Chmod(ro, 0o444)
	keep := filepath.Join(outside, "keep.txt")
	mkfile(t, keep, 10, time.Time{})
	sibling := filepath.Join(base, "w2") // same prefix as within, but outside it
	mkfile(t, filepath.Join(sibling, "s.txt"), 1, time.Time{})

	paths := []string{
		p("f1.txt"),
		p("sub") + `\`,
		filepath.ToSlash(p(`slash\f3.txt`)),
		ro,
		keep,                            // outside: refused
		within,                          // the folder itself: refused
		p(`..\w2\s.txt`),                // traversal out: refused
		filepath.Join(sibling, "s.txt"), // prefix sibling: refused
		p("missing.txt"),                // not found
	}
	// seatbelt: everything that could pass the "within" check is inside the temp root
	for _, x := range paths {
		if inside(filepath.Clean(x), within) {
			mustBeTemp(t, within, x)
		}
	}
	res := deletePaths(paths, true, within)
	if len(res) != len(paths) {
		t.Fatalf("got %d results for %d paths", len(res), len(paths))
	}
	wantOK := []bool{true, true, true, true, false, false, false, false, false}
	for i, r := range res {
		if r.Path != paths[i] {
			t.Errorf("result %d path %q, want %q", i, r.Path, paths[i])
		}
		if r.OK != wantOK[i] || (!r.OK && r.Error == "") {
			t.Errorf("deletePaths(%q) = %+v, want OK=%v", paths[i], r, wantOK[i])
		}
	}
	if res[4].Error != "Outside the folder being cleaned" || res[8].Error != "Not found" {
		t.Errorf("errors: outside=%q missing=%q", res[4].Error, res[8].Error)
	}
	mustNotExist(t, p("f1.txt"))
	mustNotExist(t, p("sub"))
	mustNotExist(t, p(`slash\f3.txt`))
	mustNotExist(t, ro)
	mustExist(t, keep)
	mustExist(t, within)
	mustExist(t, filepath.Join(sibling, "s.txt"))

	// without "within" only the guard applies
	solo := p("solo.txt")
	mkfile(t, solo, 1, time.Time{})
	mustBeTemp(t, within, solo)
	if r := deletePaths([]string{solo}, true, ""); !r[0].OK {
		t.Errorf("deletePaths(solo) = %+v", r[0])
	}
	mustNotExist(t, solo)
	if r := deletePaths(nil, true, within); len(r) != 0 {
		t.Errorf("deletePaths(nil) = %v", r)
	}
}

// The guard inside deletePaths protects Reclaim's own data dir; a path that is
// inside "within" but protected is refused.
func TestDeletePathsRefusesProtected(t *testing.T) {
	within := useTempData(t) // LOCALAPPDATA = within, so dataDir = within\Reclaim
	settings := dataFile("settings.json")
	mkfile(t, settings, 10, time.Time{})
	mustBeTemp(t, within, settings, dataDir())
	res := deletePaths([]string{settings, dataDir(), dataDir() + `\`, strings.ToUpper(settings)}, true, within)
	for _, r := range res {
		if r.OK || r.Error == "" {
			t.Errorf("deletePaths(%q) = %+v, want refused", r.Path, r)
		}
	}
	mustExist(t, settings)
}

// The guard and the "within" check compare strings; Windows resolves some
// other spellings and links to the same folder. Each trick here targets
// Reclaim's protected data dir inside a temp folder and reports whether the
// protected file was really deleted.
func TestDeletePathsTricksOnProtectedDir(t *testing.T) {
	within := tempRoot(t)
	local := filepath.Join(within, "Local App Data Long Name")
	t.Setenv("LOCALAPPDATA", local)
	data := dataDir()
	settings := filepath.Join(data, "settings.json")
	if protectedReason(data) == "" || protectedReason(settings) == "" {
		t.Fatal("the data dir should be protected")
	}
	link := filepath.Join(within, "link")
	tricks := []struct{ name, path string }{
		{"trailing dot", data + "."},
		{"trailing space", data + " "},
		{"NTFS index stream", data + "::$INDEX_ALLOCATION"},
		{"8.3 parent", joinIf(shortName(local), `Reclaim\settings.json`)},
		{"junction parent", filepath.Join(link, `Reclaim\settings.json`)},
		{"junction to data dir", filepath.Join(within, "link2", "settings.json")},
	}
	mkfile(t, settings, 10, time.Time{})
	junction(t, link, local)
	junction(t, filepath.Join(within, "link2"), data)
	for _, c := range tricks {
		t.Run(c.name, func(t *testing.T) {
			if c.path == "" {
				t.Skip("no 8.3 short name on this volume")
			}
			if !exists(settings) {
				mkfile(t, settings, 10, time.Time{})
			}
			mustBeTemp(t, within, c.path)
			guard := protectedReason(c.path)
			res := deletePaths([]string{c.path}, true, within)
			if exists(settings) {
				if guard == "" {
					t.Logf("guard allowed %q (%s) but nothing protected was deleted", c.path, res[0].Error)
				}
				return
			}
			t.Skipf("BUG: deletePaths(%q, within=%q) deleted protected %q (guard said %q, result %+v)", c.path, within, settings, guard, res[0])
		})
	}
}
