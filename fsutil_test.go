package main

// Tests for fsutil.go. Every tree is built in t.TempDir(); every delete call
// (clearDir, removeTree, removeOlder, removeFile) is preceded by mustBeTemp.

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// listNames returns the sorted names readDir finds.
func listNames(ents []Entry) []string {
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func TestReadDir(t *testing.T) {
	root := tempRoot(t)
	old := daysAgo(40).Truncate(time.Second)
	mkfile(t, filepath.Join(root, "a.txt"), 123, old)
	mkfile(t, filepath.Join(root, "Ünïcødé ✓.bin"), 7, time.Time{})
	mkfile(t, filepath.Join(root, "big.bin"), 5<<20, time.Time{})
	mkfile(t, filepath.Join(root, "sub", "inner.txt"), 1, time.Time{})
	mkdir(t, filepath.Join(root, "empty"))
	ro := filepath.Join(root, "readonly.txt")
	mkfile(t, ro, 3, time.Time{})
	os.Chmod(ro, 0o444)

	ents := readDir(root)
	if got := listNames(ents); !eq(got, []string{"a.txt", "big.bin", "empty", "readonly.txt", "sub", "Ünïcødé ✓.bin"}) {
		t.Fatalf("readDir names = %q", got)
	}
	for _, e := range ents {
		switch e.Name() {
		case "a.txt":
			if e.Size != 123 || e.IsDir() || e.link || !e.Mod.Equal(old) {
				t.Errorf("a.txt entry = %+v (want size 123, mod %v)", e, old)
			}
		case "big.bin":
			if e.Size != 5<<20 {
				t.Errorf("big.bin size = %d", e.Size)
			}
		case "sub", "empty":
			if !e.IsDir() || e.link || e.Size != 0 {
				t.Errorf("%s entry = %+v, want a plain dir", e.Name(), e)
			}
		}
	}
	// trailing backslash, empty dir, file, missing
	if got := listNames(readDir(root + `\`)); len(got) != 6 {
		t.Errorf("readDir with trailing backslash found %d entries", len(got))
	}
	if e := readDir(filepath.Join(root, "empty")); e == nil || len(e) != 0 {
		t.Errorf("readDir(empty dir) = %#v, want empty non-nil", e)
	}
	if e := readDir(filepath.Join(root, "a.txt")); e != nil {
		t.Errorf("readDir(file) = %v, want nil", e)
	}
	if e := readDir(filepath.Join(root, "missing")); e != nil {
		t.Errorf("readDir(missing) = %v, want nil", e)
	}
}

func TestWalk(t *testing.T) {
	root := tempRoot(t)
	var want int
	for i := 0; i < 5; i++ {
		for j := 0; j < 4; j++ {
			mkfile(t, filepath.Join(root, "d"+strconv.Itoa(i), "e"+strconv.Itoa(j), "f.txt"), 10, time.Time{})
			want++
		}
	}
	mkfile(t, filepath.Join(root, "top.txt"), 10, time.Time{})
	want++

	var dirs, files atomic.Int64
	var mu sync.Mutex
	seen := map[string]bool{}
	walk(root, 4, func(dir string, ents []Entry) bool {
		dirs.Add(1)
		mu.Lock()
		if seen[dir] {
			t.Errorf("dir visited twice: %s", dir)
		}
		seen[dir] = true
		mu.Unlock()
		for _, e := range ents {
			if !e.IsDir() {
				files.Add(1)
			}
		}
		return true
	})
	if dirs.Load() != 1+5+20 || int(files.Load()) != want {
		t.Errorf("walk visited %d dirs / %d files, want 26 / %d", dirs.Load(), files.Load(), want)
	}

	// returning false stops the descent
	dirs.Store(0)
	walk(root, 4, func(dir string, ents []Entry) bool {
		dirs.Add(1)
		return dir == root
	})
	if dirs.Load() != 1+5 {
		t.Errorf("walk with pruning visited %d dirs, want 6", dirs.Load())
	}

	// missing root: visit is called once with nil
	var calls int
	walk(filepath.Join(root, "missing"), 2, func(dir string, ents []Entry) bool {
		calls++
		if ents != nil {
			t.Errorf("missing root listed %v", ents)
		}
		return true
	})
	if calls != 1 {
		t.Errorf("walk(missing) called visit %d times", calls)
	}
}

func TestSizeOf(t *testing.T) {
	root := tempRoot(t)
	mkfile(t, filepath.Join(root, "old.log"), 1000, daysAgo(30))
	mkfile(t, filepath.Join(root, "new.log"), 200, time.Time{})
	mkfile(t, filepath.Join(root, "x.tmp"), 30, daysAgo(30))
	mkfile(t, filepath.Join(root, "sub", "deep", "old.bin"), 4000, daysAgo(30))
	mkfile(t, filepath.Join(root, "sub", "new.bin"), 5, time.Time{})
	mkfile(t, filepath.Join(root, "sub", "nested.log"), 77, daysAgo(30))

	if got := sizeOf(root, 0, ""); got != 5312 {
		t.Errorf("sizeOf(all) = %d, want 5312", got)
	}
	if got := sizeOf(root, 7*24*time.Hour, ""); got != 1000+30+4000+77 {
		t.Errorf("sizeOf(older than 7 days) = %d, want %d", got, 1000+30+4000+77)
	}
	if got := sizeOf(root, 0, "*.log"); got != 1200 { // top-level only
		t.Errorf("sizeOf(*.log) = %d, want 1200", got)
	}
	if got := sizeOf(filepath.Join(root, "old.log"), 0, ""); got != 1000 {
		t.Errorf("sizeOf(file) = %d", got)
	}
	if got := sizeOf(filepath.Join(root, "missing"), 0, ""); got != 0 {
		t.Errorf("sizeOf(missing) = %d", got)
	}
	if got := sizeOf(filepath.Join(root, "sub"), 0, ""); got != 4082 {
		t.Errorf("sizeOf(sub) = %d, want 4082", got)
	}
}

// Junctions are never followed when measuring or deleting; deleting one
// removes only the link.
func TestJunctionsNotFollowed(t *testing.T) {
	root := tempRoot(t)
	outside := tempRoot(t)
	keep := filepath.Join(outside, "keep.txt")
	mkfile(t, keep, 999, time.Time{})
	mkfile(t, filepath.Join(outside, "sub", "keep2.txt"), 1, time.Time{})
	mkfile(t, filepath.Join(root, "mine.txt"), 10, time.Time{})
	link := filepath.Join(root, "link")
	junction(t, link, outside)

	var linkEnt *Entry
	for _, e := range readDir(root) {
		if e.Name() == "link" {
			e := e
			linkEnt = &e
		}
	}
	if linkEnt == nil || !linkEnt.link || linkEnt.IsDir() {
		t.Fatalf("junction entry = %+v, want link=true dir=false", linkEnt)
	}
	if !isLink(link) || isLink(root) {
		t.Errorf("isLink(link)=%v isLink(root)=%v", isLink(link), isLink(root))
	}
	if got := sizeOf(root, 0, ""); got != 10 {
		t.Errorf("sizeOf counted the junction target: %d, want 10", got)
	}
	if got := sizeOf(link, 0, ""); got != 0 {
		t.Errorf("sizeOf(junction) = %d, want 0", got)
	}

	// removeTree on the junction removes the link only
	mustBeTemp(t, root, link)
	removeTree(link)
	mustNotExist(t, link)
	mustExist(t, keep)

	// clearDir on a folder holding a junction removes the link only
	junction(t, link, outside)
	mustBeTemp(t, root, link)
	clearDir(root)
	mustNotExist(t, link)
	mustNotExist(t, filepath.Join(root, "mine.txt"))
	mustExist(t, root)
	mustExist(t, keep)
	mustExist(t, filepath.Join(outside, "sub", "keep2.txt"))
}

func TestClearDir(t *testing.T) {
	root := tempRoot(t)
	target := filepath.Join(root, "target")
	mkfile(t, filepath.Join(target, "a.txt"), 10, time.Time{})
	mkfile(t, filepath.Join(target, "s1", "s2", "s3", "b.txt"), 10, time.Time{})
	mkdir(t, filepath.Join(target, "emptydir", "inner"))
	ro := filepath.Join(target, "s1", "readonly.txt")
	mkfile(t, ro, 10, time.Time{})
	if err := os.Chmod(ro, 0o444); err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(root, "target2", "keep.txt") // same name prefix, must survive
	mkfile(t, sibling, 10, time.Time{})

	mustBeTemp(t, root, target)
	clearDir(target)
	if fi, err := os.Stat(target); err != nil || !fi.IsDir() {
		t.Fatalf("clearDir removed the folder itself: %v", err)
	}
	if ents := readDir(target); len(ents) != 0 {
		t.Errorf("clearDir left %q", listNames(ents))
	}
	mustExist(t, sibling)

	// clearDir on a missing folder is harmless
	clearDir(filepath.Join(root, "missing"))
}

func TestRemoveTree(t *testing.T) {
	root := tempRoot(t)
	dir := filepath.Join(root, "tree")
	mkfile(t, filepath.Join(dir, "a", "b", "c.txt"), 10, time.Time{})
	ro := filepath.Join(dir, "ro.txt")
	mkfile(t, ro, 1, time.Time{})
	os.Chmod(ro, 0o444)
	file := filepath.Join(root, "single.txt")
	mkfile(t, file, 1, time.Time{})
	roFile := filepath.Join(root, "single-ro.txt")
	mkfile(t, roFile, 1, time.Time{})
	os.Chmod(roFile, 0o444)
	keep := filepath.Join(root, "keep.txt")
	mkfile(t, keep, 1, time.Time{})

	mustBeTemp(t, root, dir, file, roFile)
	removeTree(dir)
	removeTree(file)
	removeTree(roFile)
	removeTree(filepath.Join(root, "missing")) // no-op
	mustNotExist(t, dir)
	mustNotExist(t, file)
	mustNotExist(t, roFile)
	mustExist(t, keep)
}

func TestRemoveOlder(t *testing.T) {
	root := tempRoot(t)
	old, recent := daysAgo(10), time.Now()
	p := func(rel string) string { return filepath.Join(root, rel) }
	mkfile(t, p("old.txt"), 10, old)
	mkfile(t, p("new.txt"), 10, recent)
	// An old-looking folder with a file edited today, deep inside.
	mkfile(t, p(`olddir\old.txt`), 10, old)
	mkfile(t, p(`olddir\a\b\c\d\today.txt`), 10, recent)
	mkfile(t, p(`olddir\a\b\c\d\old.txt`), 10, old)
	for _, d := range []string{`olddir\a\b\c\d`, `olddir\a\b\c`, `olddir\a\b`, `olddir\a`, "olddir"} {
		setMod(t, p(d), old)
	}
	// A folder that is old all the way down goes away completely.
	mkfile(t, p(`dead\sub\x.txt`), 10, old)
	setMod(t, p(`dead\sub`), old)
	setMod(t, p("dead"), old)
	mkfile(t, p(`newdir\old2.txt`), 10, old)
	mkfile(t, p(`newdir\new2.txt`), 10, recent)
	mkdir(t, p(`newdir\emptynew`))

	const age = 5 * 24 * time.Hour
	if got := sizeOf(root, age, ""); got != 50 {
		t.Errorf("sizeOf(older) = %d, want 50 (exactly what will be deleted)", got)
	}
	mustBeTemp(t, root, p("old.txt"), p("olddir"), p("newdir"), p("dead"))
	removeOlder(root, age)
	mustNotExist(t, p("old.txt"))
	mustNotExist(t, p(`olddir\old.txt`))
	mustNotExist(t, p(`olddir\a\b\c\d\old.txt`))
	mustExist(t, p(`olddir\a\b\c\d\today.txt`)) // this one used to be lost
	mustNotExist(t, p("dead"))
	mustNotExist(t, p(`newdir\old2.txt`))
	mustExist(t, p(`newdir\new2.txt`))
	mustExist(t, p(`newdir\emptynew`)) // a new empty folder stays
	mustExist(t, p("new.txt"))
	mustExist(t, root)
	if got := sizeOf(root, age, ""); got != 0 {
		t.Errorf("%d old bytes left behind", got)
	}
}

// A file that arrived today keeps its place even if its "modified" date is old
// (unzipped archives, downloads that keep the server's date).
func TestAgeUsesArrivalDate(t *testing.T) {
	root := tempRoot(t)
	f := filepath.Join(root, "unzipped.dll")
	mkfile(t, f, 10, time.Time{})
	if err := os.Chtimes(f, daysAgo(900), daysAgo(900)); err != nil { // "modified" only
		t.Fatal(err)
	}
	if got := sizeOf(root, 24*time.Hour, ""); got != 0 {
		t.Errorf("a file that arrived today was counted as old (%d bytes)", got)
	}
	mustBeTemp(t, root, f)
	removeOlder(root, 24*time.Hour)
	mustExist(t, f)
}

// Protected paths survive every kind of sweep, together with their parents.
func TestSweeperSkips(t *testing.T) {
	root := tempRoot(t)
	p := func(rel string) string { return filepath.Join(root, rel) }
	old := daysAgo(10)
	for _, f := range []string{`t\a.txt`, `t\keep\b.txt`, `t\c\one.txt`, `t\c\two.txt`} {
		mkfile(t, p(f), 10, old)
	}
	skip := func(x string) bool { return under(x, p(`t\keep`)) || under(x, p(`t\c\two.txt`)) }
	if got := sizeWith(p("t"), 0, "", walkOpts{par: 4, skip: skip}); got != 20 {
		t.Errorf("size without protected paths = %d, want 20", got)
	}
	mustBeTemp(t, root, p("t"))
	sweeper{skip: skip}.older(p("t"), time.Hour)
	mustNotExist(t, p(`t\a.txt`))
	mustExist(t, p(`t\keep\b.txt`))
	mustExist(t, p(`t\c\two.txt`))
	mkfile(t, p(`t\a.txt`), 10, old)
	sweeper{skip: skip}.tree(p("t"))
	mustNotExist(t, p(`t\a.txt`))
	mustNotExist(t, p(`t\c\one.txt`))
	mustExist(t, p(`t\keep\b.txt`))
	mustExist(t, p(`t\c\two.txt`))
}

func TestWalkStops(t *testing.T) {
	root := tempRoot(t)
	for i := 0; i < 50; i++ {
		mkdir(t, filepath.Join(root, "d"+strings.Repeat("x", i+1), "sub"))
	}
	var stop atomic.Bool
	var n atomic.Int32
	walkWith(root, walkOpts{par: 1, stop: &stop}, func(string, []Entry) bool {
		if n.Add(1) == 3 {
			stop.Store(true)
		}
		return true
	})
	if n.Load() != 3 {
		t.Errorf("visited %d folders after stop, want 3", n.Load())
	}
}

func TestLimiterResize(t *testing.T) {
	l := newLimiter(1)
	l.acquire()
	got := make(chan bool)
	go func() { l.acquire(); got <- true }()
	select {
	case <-got:
		t.Fatal("second acquire should wait")
	case <-time.After(30 * time.Millisecond):
	}
	l.setMax(2)
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("raising the limit should let the waiter in")
	}
	l.release()
	l.release()
}

func TestLinkTags(t *testing.T) {
	for _, c := range []struct {
		dir  bool
		tag  uint32
		want bool
	}{
		{true, 0xA0000003, true},   // junction
		{true, 0xA000000C, true},   // symlink
		{false, 0xA000000C, true},  // symlink
		{true, 0x9000701A, false},  // OneDrive folder
		{false, 0x9000701A, false}, // OneDrive file
		{false, 0x80000017, false}, // compressed by Windows
		{false, 0x8000001B, true},  // app alias
		{true, 0x9000001C, true},   // unknown folder type: don't enter
	} {
		if got := isLinkTag(c.dir, c.tag); got != c.want {
			t.Errorf("isLinkTag(%v, %#x) = %v", c.dir, c.tag, got)
		}
	}
}

// Paths over 260 characters work for listing, measuring and deleting.
func TestLongPaths(t *testing.T) {
	root := tempRoot(t)
	deep := root
	for i := 0; i < 6; i++ {
		deep = filepath.Join(deep, strings.Repeat("L", 50)+strconv.Itoa(i))
	}
	file := filepath.Join(deep, "long-file-name.txt")
	if len(file) <= 300 {
		t.Fatalf("path only %d chars", len(file))
	}
	mkfile(t, file, 1234, time.Time{})

	if ents := readDir(deep); len(ents) != 1 || ents[0].Size != 1234 {
		t.Errorf("readDir(long) = %+v", ents)
	}
	if got := sizeOf(root, 0, ""); got != 1234 {
		t.Errorf("sizeOf(tree with long path) = %d, want 1234", got)
	}
	if got := sizeOf(file, 0, ""); got != 1234 {
		t.Errorf("sizeOf(long file) = %d", got)
	}
	var found bool
	walk(root, 4, func(dir string, ents []Entry) bool {
		if dir == deep && len(ents) == 1 {
			found = true
		}
		return true
	})
	if !found {
		t.Error("walk did not reach the long folder")
	}
	if !exists(file) {
		t.Error("exists(long file) = false")
	}
	top := filepath.Join(root, strings.Repeat("L", 50)+"0")
	mustBeTemp(t, root, top)
	clearDir(top)
	if ents := readDir(top); ents == nil || len(ents) != 0 {
		t.Errorf("clearDir(long tree) left %v", ents)
	}
	removeTree(top)
	mustNotExist(t, top)
}

func TestFsutilHelpers(t *testing.T) {
	for in, want := range map[string]string{
		`C:\x`:           `\\?\C:\x`,
		`\\?\C:\x`:       `\\?\C:\x`,
		`\\server\share`: `\\server\share`,
	} {
		if got := longPath(in); got != want {
			t.Errorf("longPath(%q) = %q, want %q", in, got, want)
		}
	}
	t.Setenv("RECLAIM_TEST_INT", "5")
	if envInt("RECLAIM_TEST_INT", 8) != 5 {
		t.Error("envInt did not read 5")
	}
	for _, bad := range []string{"", "abc", "0", "-3"} {
		t.Setenv("RECLAIM_TEST_INT", bad)
		if envInt("RECLAIM_TEST_INT", 8) != 8 {
			t.Errorf("envInt(%q) should fall back to the default", bad)
		}
	}
	root := tempRoot(t)
	f := filepath.Join(root, "f")
	mkfile(t, f, 1, time.Time{})
	if !exists(f) || !exists(root) || exists(filepath.Join(root, "nope")) {
		t.Error("exists() wrong")
	}
	e := Entry{name: "n", dir: true}
	if e.Name() != "n" || !e.IsDir() {
		t.Error("Entry accessors")
	}
}
