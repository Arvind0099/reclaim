package main

// Tests for the ways a delete could take more than the user meant: duplicates
// whose other copy is gone, protected folders reached by another name, damaged
// settings, deletes that only half succeed. Everything happens in temp folders.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// lockFile keeps a file open so that it can't be deleted.
func lockFile(t *testing.T, p string) (unlock func()) {
	t.Helper()
	u, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(u, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	done := false
	unlock = func() {
		if !done {
			done = true
			syscall.CloseHandle(h)
		}
	}
	t.Cleanup(unlock)
	return unlock
}

// A file deleted while its folder is being compared must not be listed as the
// copy to keep: "select all other copies" would then delete the last one.
func TestDupsForgetFilesDeletedMeanwhile(t *testing.T) {
	root := tempRoot(t)
	b := randBytes(1, 4000)
	for _, n := range []string{"a.bin", "b.bin", "c.bin", `sub\d.bin`} {
		writeBytes(t, filepath.Join(root, n), b)
	}
	two := randBytes(2, 5000)
	writeBytes(t, filepath.Join(root, "x.bin"), two)
	writeBytes(t, filepath.Join(root, "y.bin"), two)

	d := &FolderScan{}
	d.Scan(root)
	run := d.beginDups(1)
	if run == nil {
		t.Fatal("not started")
	}
	d.Remove(map[string]bool{strings.ToLower(filepath.Join(root, "a.bin")): true, strings.ToLower(filepath.Join(root, "x.bin")): true})
	run()
	if len(d.DupGroups) != 1 || len(d.DupGroups[0].Files) != 3 || d.DupGroups[0].Wasted != 8000 {
		t.Fatalf("groups = %+v, want only b, c and d", d.DupGroups)
	}
	for _, f := range d.DupGroups[0].Files {
		if f.Rel == "a.bin" {
			t.Error("a deleted file is listed as a copy")
		}
	}
}

func TestDuplicateNeedsItsCopy(t *testing.T) {
	useTempData(t)
	root := tempRoot(t)
	p := func(n string) string { return filepath.Join(root, n) }
	b := randBytes(1, 3000)
	for _, n := range []string{"pick1", "stay1", "pick2", "pick3", "pick4", `dir\stay4`, "pick5", "stay5"} {
		writeBytes(t, p(n), b)
	}
	writeBytes(t, p("changed3"), b[:2000])
	req := DeleteReq{Paths: []string{p("pick1"), p("pick2"), p("pick3"), p("pick4"), p("dir"), p("pick5")}, Permanent: true, Within: root,
		Copies: map[string][]string{
			p("pick1"): {p("stay1")},
			p("pick2"): {p("never-there")},           // deleted in Explorer meanwhile
			p("pick3"): {p("changed3"), p("pick3")},  // another size; the file itself is no copy
			p("pick4"): {p(`dir\stay4`)},             // goes with its folder
			p("pick5"): {p("gone-too"), p(`STAY5`)}}} // one of two is enough
	mustBeTemp(t, root, req.Paths...)
	res := req.run(nil)
	for i, want := range []bool{true, false, false, false, true, true} {
		if res[i].OK != want || res[i].OK == (res[i].Error != "") {
			t.Errorf("%s: %+v, want OK=%v", filepath.Base(req.Paths[i]), res[i], want)
		}
	}
	for _, n := range []string{"stay1", "pick2", "pick3", "pick4", "stay5"} {
		mustExist(t, p(n))
	}
}

func TestOlderVersions(t *testing.T) {
	same := func(s string) string { return s }
	for _, c := range []struct {
		in     []string
		old    []string
		newest string
	}{
		{[]string{"1.9.0", "1.10.0", "1.2.0"}, []string{"1.9.0", "1.2.0"}, "1.10.0"},
		{[]string{"3.4.8-beta3", "3.4.9-beta1"}, []string{"3.4.8-beta3"}, "3.4.9-beta1"},
		{[]string{"3.4.9-beta2", "3.4.9-beta10"}, []string{"3.4.9-beta2"}, "3.4.9-beta10"},
		{[]string{"2.0.0", "2.0.1-beta1"}, []string{"2.0.0"}, "2.0.1-beta1"},
		{[]string{"2.0.1", "2.0.1-rc1"}, []string{"2.0.1-rc1"}, "2.0.1"},
		{[]string{"1.0-alpha", "1.0-beta"}, []string{"1.0-alpha"}, "1.0-beta"},
		{[]string{"1.2", "1.2.0"}, nil, ""},                 // the same version twice
		{[]string{"1.0.0+build1", "1.0.0+build2"}, nil, ""}, // can't tell
		{[]string{"1.0.0", "current"}, nil, ""},             // not a version
		{[]string{"1.0.0"}, nil, ""},
		{nil, nil, ""},
	} {
		old, newest := olderVersions(c.in, same)
		if !eq(old, c.old) || newest != c.newest {
			t.Errorf("olderVersions(%q) = %q, %q; want %q, %q", c.in, old, newest, c.old, c.newest)
		}
	}
}

func TestSquirrelBetaKeepsTheCurrentVersion(t *testing.T) {
	_, local, _ := fakeProfile(t)
	app := filepath.Join(local, "BetaApp")
	mkfile(t, filepath.Join(app, "Update.exe"), 10, time.Time{})
	for _, v := range []string{"app-3.4.8-beta3", "app-3.4.9-beta1"} {
		mkfile(t, filepath.Join(app, v, "x.dll"), 100, time.Time{})
	}
	x := targetByID(t, "old-BetaApp")
	if x == nil || !eq(x.Paths, []string{filepath.Join(app, "app-3.4.8-beta3")}) || !strings.Contains(x.Note, "3.4.9-beta1") {
		t.Errorf("item = %+v", x)
	}
}

// Only what comes back by itself may be in a "safe" item.
func TestSafeItemsLeaveWhatTheUserMade(t *testing.T) {
	home, local, _ := fakeProfile(t)
	t.Setenv("ANDROID_AVD_HOME", "")
	mkfile(t, filepath.Join(home, `.android\avd\Pixel.avd\snapshots\default_boot\ram.bin`), 10, time.Time{})
	mkfile(t, filepath.Join(home, `.android\avd\Pixel.avd\snapshots\my_state\ram.bin`), 10, time.Time{})
	mkfile(t, filepath.Join(local, `Microsoft\Windows\INetCache\Content.Outlook\AB12\offer.docx`), 10, time.Time{})
	for id, kept := range map[string]string{
		"android-snap": filepath.Join(home, `.android\avd\Pixel.avd\snapshots\my_state`),
		"win-inet":     filepath.Join(local, `Microsoft\Windows\INetCache\Content.Outlook`),
	} {
		x := targetByID(t, id)
		if x == nil {
			t.Fatalf("%s is missing", id)
		}
		for _, p := range x.Paths {
			if under(kept, p) {
				t.Errorf("%s would clean %s", id, kept)
			}
		}
	}
}

// A protected folder stays protected when an item reaches it by a short name
// or through a junction.
func TestCleanupFindsProtectedFoldersByAnyName(t *testing.T) {
	useTempData(t)
	root := tempRoot(t)
	long := filepath.Join(root, "a folder with a long name")
	mkfile(t, filepath.Join(long, `temp\junk.bin`), 100, time.Time{})
	mkfile(t, filepath.Join(long, `temp\mine\keep.bin`), 1000, time.Time{})
	if err := addProtected(filepath.Join(long, `temp\mine`)); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	junction(t, link, long)
	ways := []string{filepath.Join(link, "temp")}
	if s := shortName(long); s != "" {
		ways = append(ways, filepath.Join(s, "temp"))
	}
	for _, p := range ways {
		writeBytes(t, filepath.Join(long, `temp\junk.bin`), make([]byte, 100))
		x := &Target{ID: "x", Paths: []string{p}}
		if n := x.Size(); n != 100 {
			t.Errorf("%s: size = %d, want 100 without the protected folder", p, n)
		}
		if !sameFile(p, filepath.Join(long, "temp")) { // p is the temp folder by another name
			t.Fatalf("SAFETY: %s is another folder", p)
		}
		mustBeTemp(t, root, filepath.Join(long, "temp"))
		x.Clean(nil)
		mustNotExist(t, filepath.Join(long, `temp\junk.bin`))
		mustExist(t, filepath.Join(long, `temp\mine\keep.bin`))
	}
}

// When the settings can't be read, nobody knows what is protected: nothing may
// be deleted, and the file must not be overwritten.
func TestDamagedSettingsStopEveryDelete(t *testing.T) {
	a, root, ids := testJob(t, 1)
	victim := filepath.Join(root, `item-0\x.bin`)
	if err := os.MkdirAll(dataDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	damaged := `{"protect": ["` + strings.ReplaceAll(root, `\`, `\\`) + `"], "never": ["item-0",}`
	if err := os.WriteFile(dataFile("settings.json"), []byte(damaged), 0o644); err != nil {
		t.Fatal(err)
	}
	protectCache.Lock()
	protectCache.key = "" // the app would have read the file at its start
	protectCache.Unlock()

	if r := protectedReason(victim); !strings.Contains(r, "settings") {
		t.Errorf("protectedReason = %q", r)
	}
	mustBeTemp(t, root, victim)
	if res := deletePaths([]string{victim}, true, ""); res[0].OK {
		t.Error("deleted although the protected folders are unknown")
	}
	if job, _ := a.Clean(ids, "app"); job != nil {
		<-job.done
		t.Error("cleaned although the never-clean list is unknown")
	}
	a.defs["item-0"].Clean(nil)
	mustExist(t, victim)
	if st := a.State(); st["problem"] == "" {
		t.Error("the page is not told")
	}
	if setNever("x", true) == nil || addProtected(root) == nil {
		t.Error("saving would overwrite the damaged file")
	}
	if b, _ := os.ReadFile(dataFile("settings.json")); string(b) != damaged {
		t.Errorf("settings.json was changed: %s", b)
	}

	if err := resetSettings(); err != nil {
		t.Fatal(err)
	}
	mustExist(t, dataFile("settings.json.bad"))
	if _, err := checkSettings(); err != nil || protectedReason(victim) != "" || a.State()["problem"] != "" {
		t.Errorf("after the reset: %v, %q", err, protectedReason(victim))
	}
	if err := setNever("x", true); err != nil {
		t.Error(err)
	}
}

func TestSystemFoldersOnTheDriveRoot(t *testing.T) {
	for _, n := range []string{"inetpub", "PerfLogs"} {
		if protectedReason(systemDrive()+`:\`+n) == "" {
			t.Errorf("%s is not protected", n)
		}
	}
}

// A folder with one locked file: the rest is gone, and the results, the
// history and every open list have to say so.
func TestPartlyDeletedFolder(t *testing.T) {
	useTempData(t)
	root := tempRoot(t)
	p := func(n string) string { return filepath.Join(root, n) }
	mkfile(t, p(`big\a.bin`), 3000, time.Time{})
	mkfile(t, p(`big\sub\b.bin`), 2000, time.Time{})
	mkfile(t, p(`big\sub\locked.bin`), 400, time.Time{})
	mkfile(t, p(`other\c.bin`), 50, time.Time{})
	a := newApp(false)
	a.smap.Scan([]string{root})
	d, err := a.folders.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.Status == "done" })
	s, err := a.searches.Start(0, SearchReq{Root: root, Kind: "files"})
	if err != nil {
		t.Fatal(err)
	}
	<-s.finished

	unlock := lockFile(t, p(`big\sub\locked.bin`))
	mustBeTemp(t, root, p("big"))
	res := a.Delete(DeleteReq{Paths: []string{p("big")}, Sizes: []float64{5400}, Permanent: true, Within: root, Source: "map"})
	unlock()
	if r := res[0]; r.OK || !r.Partial || r.Freed != 5000 || !strings.Contains(r.Error, "partly") {
		t.Errorf("result = %+v", r)
	}
	if a.smap.Root.Total != 450 || a.smap.Root.Files != 2 || a.smap.find(p("big")).Total != 400 || a.smap.find(p(`big\sub`)).Path != p(`big\sub`) {
		t.Errorf("map: %d bytes in %d files, big has %d", a.smap.Root.Total, a.smap.Root.Files, a.smap.find(p("big")).Total)
	}
	if d.Total != 450 || len(d.all) != 2 {
		t.Errorf("folder: %v bytes, %d files", d.Total, len(d.all))
	}
	if len(s.hits) != 2 || s.bytes != 450 {
		t.Errorf("search: %d hits, %v bytes", len(s.hits), s.bytes)
	}
	h := loadHistory()
	if len(h) != 1 || h[0].Freed != 5000 || h[0].Failed != 1 {
		t.Errorf("history = %+v", h)
	}
	if log := readAudit(0, ""); len(log) != 1 || log[0].OK || log[0].Size != 5000 {
		t.Errorf("audit = %+v", log)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out")
		}
	}
}

// Closing Reclaim must not lose the record of a delete that is running.
func TestCloseWaitsForDeletes(t *testing.T) {
	a := newApp(false)
	del := &deletion{1, true, time.Now()}
	a.deletes = append(a.deletes, del)
	var done atomic.Bool
	go func() { a.finish(); done.Store(true) }()
	waitFor(t, a.closing.Load)
	time.Sleep(120 * time.Millisecond)
	if done.Load() {
		t.Fatal("closed during a delete")
	}
	a.mu.Lock()
	a.deletes = slices.Delete(a.deletes, 0, 1)
	a.mu.Unlock()
	waitFor(t, done.Load)

	// nothing new is deleted once Reclaim is closing
	root := tempRoot(t)
	p := filepath.Join(root, "f")
	mkfile(t, p, 10, time.Time{})
	mustBeTemp(t, root, p)
	if res := (DeleteReq{Paths: []string{p}, Permanent: true}).run(&a.closing); res[0].OK || !strings.Contains(res[0].Error, "Stopped") {
		t.Errorf("result = %+v", res[0])
	}
	mustExist(t, p)
}

// What the page says before a delete.
func TestInspect(t *testing.T) {
	useTempData(t)
	root := tempRoot(t)
	cloud := filepath.Join(root, "OneDrive")
	mkfile(t, filepath.Join(root, "plain.bin"), 100, time.Time{})
	mkfile(t, filepath.Join(cloud, `pics\here.jpg`), 200, time.Time{})
	online := filepath.Join(cloud, `pics\online.jpg`)
	mkfile(t, online, 5000, time.Time{})
	u, _ := syscall.UTF16PtrFromString(online)
	if err := syscall.SetFileAttributes(u, 0x1000); err != nil { // "offline", as cloud files have it
		t.Fatal(err)
	}
	t.Setenv("OneDrive", cloud)
	t.Setenv("OneDriveConsumer", "")
	t.Setenv("OneDriveCommercial", "")

	if got, want := inspect([]string{filepath.Join(root, "plain.bin")}, time.Minute), (DeleteInfo{Files: 1, Bytes: 100}); got != want {
		t.Errorf("a plain file: %+v", got)
	}
	want := DeleteInfo{Files: 2, Bytes: 200, Online: 1, OnlineBytes: 5000, OneDrive: true}
	if got := inspect([]string{filepath.Join(cloud, "pics")}, time.Minute); got != want {
		t.Errorf("a OneDrive folder: %+v", got)
	}
	if got := inspect([]string{online}, time.Minute); got.Online != 1 || got.Bytes != 0 || !got.OneDrive {
		t.Errorf("an online-only file: %+v", got)
	}
	if got := inspect([]string{"", `relative\x`, `\\server\share\x`, filepath.Join(root, "missing")}, time.Minute); got != (DeleteInfo{}) {
		t.Errorf("odd paths: %+v", got)
	}
}

func TestSearchEmptyFoldersByName(t *testing.T) {
	root := tempRoot(t)
	mkdir(t, filepath.Join(root, "foo-old"))
	mkdir(t, filepath.Join(root, "bar"))
	s, err := (&Searches{}).Start(0, SearchReq{Root: root, Kind: "empty", Query: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	<-s.finished
	if len(s.hits) != 1 || s.hits[0].Name != "foo-old" {
		t.Errorf("hits = %+v", s.hits)
	}
}
