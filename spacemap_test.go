package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mkbig makes a file of n bytes quickly (the map lists files of 20 MB and up).
func mkbig(t *testing.T, p string, n int64) {
	t.Helper()
	mkdir(t, filepath.Dir(p))
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(n); err != nil {
		t.Fatal(err)
	}
}

func TestSpaceMapRemoveKeepsTotalsRight(t *testing.T) {
	root := tempRoot(t)
	const big = 21 << 20
	mkfile(t, filepath.Join(root, `a\x.bin`), 1000, daysAgo(30))
	mkfile(t, filepath.Join(root, `a\b\y.bin`), 2000, daysAgo(1))
	mkfile(t, filepath.Join(root, `c\z.bin`), 500, daysAgo(30))
	mkbig(t, filepath.Join(root, "big.iso"), big)
	setMod(t, filepath.Join(root, "big.iso"), daysAgo(2))

	var m SpaceMap
	m.Scan([]string{root})
	r := m.Root
	if r.Total != 3500+big || r.Files != 4 || r.Recent != 2000+big {
		t.Fatalf("after scan: total %d files %d recent %d", r.Total, r.Files, r.Recent)
	}
	if got := m.JSON(MapQuery{Path: root})["big"].([]mapFile); len(got) != 1 || got[0].Protected != "" || got[0].Cat != "Disk image" {
		t.Fatalf("big files: %+v", got)
	}

	// A folder: it and everything below it leave the map.
	m.Remove([]string{filepath.Join(root, "a")})
	if r.Total != 500+big || r.Files != 2 || r.Recent != big {
		t.Fatalf("after folder: total %d files %d recent %d", r.Total, r.Files, r.Recent)
	}
	if len(r.Children) != 1 || r.Children[0].Name != "c" {
		t.Fatalf("children: %d", len(r.Children))
	}
	// A deleted folder that is still open in the UI falls back to its nearest parent.
	if n := m.JSON(MapQuery{Path: filepath.Join(root, `a\b`)})["node"].(map[string]any); n["path"] != root {
		t.Fatalf("fallback node: %v", n["path"])
	}

	// A big file.
	m.Remove([]string{filepath.Join(root, "BIG.iso")}) // case doesn't matter on Windows
	if r.Total != 500 || r.Files != 1 || r.Recent != 0 || r.own != 0 || len(r.Big) != 0 {
		t.Fatalf("after file: total %d files %d recent %d own %d big %d", r.Total, r.Files, r.Recent, r.own, len(r.Big))
	}
	for _, ty := range m.JSON(MapQuery{Path: root})["types"].([]map[string]any) {
		if ty["cat"] == "Disk image" {
			t.Fatalf("deleted file still counted in types: %v", ty)
		}
	}

	// Paths the map doesn't know, and the root itself, change nothing.
	m.Remove([]string{filepath.Join(root, "nope"), filepath.Join(root, `c\z.bin`), root})
	if r.Total != 500 || m.Root == nil {
		t.Fatalf("unknown paths changed the map: total %d", r.Total)
	}
}

func TestSpaceMapSeveralRoots(t *testing.T) {
	base := tempRoot(t)
	one, two := filepath.Join(base, "one"), filepath.Join(base, "two")
	const big = 22 << 20
	mkfile(t, filepath.Join(one, `v\clip.mp4`), 3000, time.Time{})
	mkbig(t, filepath.Join(one, `v\deep\movie.mkv`), big)
	mkfile(t, filepath.Join(two, `docs\a.pdf`), 700, time.Time{})
	mkfile(t, filepath.Join(one, `v\inner.txt`), 10, time.Time{})

	var m SpaceMap
	// "one\v" is inside "one", so it is dropped (not counted twice); missing roots are ignored.
	m.Scan([]string{two, filepath.Join(one, "v"), one, filepath.Join(base, "missing")})
	if len(m.Roots) != 2 {
		t.Fatalf("roots: %v", m.Roots)
	}
	r := m.Root
	if r.Path != "" || r.Name != "Selected locations" || len(r.Children) != 2 {
		t.Fatalf("top node: %q %q %d", r.Path, r.Name, len(r.Children))
	}
	if r.Total != 3000+big+700+10 || r.Files != 4 {
		t.Fatalf("total %d files %d", r.Total, r.Files)
	}

	// Crumbs start at the virtual top node.
	o := m.JSON(MapQuery{Path: filepath.Join(one, "v")})
	crumbs := o["crumbs"].([]map[string]any)
	if len(crumbs) != 3 || crumbs[0]["path"] != "" || crumbs[1]["path"] != one {
		t.Fatalf("crumbs: %v", crumbs)
	}
	// Types of the whole folder, biggest first.
	types := o["types"].([]map[string]any)
	if types[0]["cat"] != "Video" || types[0]["size"].(int64) != 3000+big || types[0]["count"].(int64) != 2 {
		t.Fatalf("types: %v", types)
	}
	// Big files: only directly here, or anywhere below; optionally one type.
	if len(o["big"].([]mapFile)) != 0 {
		t.Fatal("no big file sits directly in v")
	}
	deep := m.JSON(MapQuery{Path: "", Deep: true, Cat: "Video"})["big"].([]mapFile)
	if len(deep) != 1 || deep[0].Name != "movie.mkv" {
		t.Fatalf("deep big files: %+v", deep)
	}
	if n := len(m.JSON(MapQuery{Deep: true, Cat: "Document"})["big"].([]mapFile)); n != 0 {
		t.Fatalf("type filter: %d", n)
	}
	// The top node is never deletable.
	if m.JSON(MapQuery{})["node"].(map[string]any)["protected"] == "" {
		t.Error("the virtual top node must be protected")
	}

	// Removing a file below one root shrinks that root and the top node.
	m.Remove([]string{filepath.Join(one, `v\deep\movie.mkv`)})
	if r.Total != 3000+700+10 || r.Files != 3 {
		t.Fatalf("after remove: total %d files %d", r.Total, r.Files)
	}
	if x := m.index[strings.ToLower(one)]; x.Total != 3010 {
		t.Fatalf("root one total %d", x.Total)
	}
}

func TestSpaceMapMarksProtectedFolders(t *testing.T) {
	var m SpaceMap
	m.Root = &mapNode{Name: `C:\`, Path: `C:\`}
	win := &mapNode{Name: "Windows", Path: os.Getenv("SystemRoot")}
	m.Root.Children = []*mapNode{win}
	m.index = map[string]*mapNode{`c:\`: m.Root}
	m.Status = "done"
	o := m.JSON(MapQuery{})
	if o["node"].(map[string]any)["protected"] == "" {
		t.Error("the drive root should be marked protected")
	}
	if o["children"].([]map[string]any)[0]["protected"] == "" {
		t.Error("the Windows folder should be marked protected")
	}
}

func TestSearchSeveralRoots(t *testing.T) {
	base := tempRoot(t)
	one, two := filepath.Join(base, "one"), filepath.Join(base, "two")
	mkfile(t, filepath.Join(one, "a.iso"), 100, time.Time{})
	mkfile(t, filepath.Join(two, `x\b.iso`), 200, time.Time{})
	mkfile(t, filepath.Join(two, "c.txt"), 300, time.Time{})
	var s Search
	if err := s.Start(SearchReq{Roots: []string{one, two, filepath.Join(two, "x")}, Exts: []string{"iso"}}); err != nil {
		t.Fatal(err)
	}
	<-s.finished
	o := s.JSON(true, 0)
	if o["count"].(int64) != 2 { // b.iso is found once, although two\x is also a root
		t.Fatalf("count %v", o["count"])
	}
	if req := o["req"].(SearchReq); len(req.Roots) != 2 {
		t.Fatalf("roots: %v", req.Roots)
	}
	if err := s.Start(SearchReq{Roots: []string{one, filepath.Join(base, "missing")}}); err == nil {
		t.Error("a missing root should be an error")
	}
}

func TestDeleteWithinAnyMappedRoot(t *testing.T) {
	base := tempRoot(t)
	one, two, other := filepath.Join(base, "one"), filepath.Join(base, "two"), filepath.Join(base, "other")
	a, b, c := filepath.Join(one, `x\a.bin`), filepath.Join(two, "b.bin"), filepath.Join(other, "c.bin")
	for _, p := range []string{a, b, c} {
		mkfile(t, p, 10, time.Time{})
	}
	mustBeTemp(t, base, a, b, c)
	res := deleteWithinAny([]string{a, c, b, one}, true, []string{one, two})
	if !res[0].OK || !res[2].OK {
		t.Fatalf("files inside a mapped root should be deleted: %+v", res)
	}
	if res[1].OK || res[1].Error != "Outside the mapped folders" {
		t.Fatalf("a file outside every mapped root must be refused: %+v", res[1])
	}
	if res[3].OK { // a mapped root itself is not "inside" it
		t.Fatalf("the mapped root itself must be refused: %+v", res[3])
	}
	mustNotExist(t, a)
	mustNotExist(t, b)
	mustExist(t, c)
	mustExist(t, one)
}
