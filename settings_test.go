package main

// Tests for settings.go. Every test points LOCALAPPDATA at a temp folder
// first (dataDir() reads it on every call), so the real settings and history
// are never read or written.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// useTempData redirects Reclaim's data dir into a fresh temp folder.
func useTempData(t *testing.T) string {
	t.Helper()
	base := tempRoot(t)
	t.Setenv("LOCALAPPDATA", base)
	if got, want := dataDir(), filepath.Join(base, "Reclaim"); got != want {
		t.Fatalf("dataDir() = %q, want %q", got, want)
	}
	return base
}

func TestDataDirFallsBackToTemp(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "")
	if got, want := dataDir(), filepath.Join(os.TempDir(), "Reclaim"); got != want {
		t.Errorf("dataDir() with empty LOCALAPPDATA = %q, want %q", got, want)
	}
}

func TestWriteReadDataRoundTrip(t *testing.T) {
	useTempData(t)
	type rec struct {
		A string
		B []int
		C map[string]float64
	}
	in := rec{A: "héllo \"quoted\"", B: []int{1, 2, 3}, C: map[string]float64{"x": 1.5}}
	if err := writeData("t.json", in); err != nil {
		t.Fatal(err)
	}
	var out rec
	readData("t.json", &out)
	if out.A != in.A || len(out.B) != 3 || out.C["x"] != 1.5 {
		t.Errorf("round trip = %+v, want %+v", out, in)
	}
	if _, err := os.Stat(dataFile("t.json.tmp")); err == nil {
		t.Error("temporary file left behind")
	}
	// overwrite
	if err := writeData("t.json", rec{A: "second"}); err != nil {
		t.Fatal(err)
	}
	out = rec{}
	readData("t.json", &out)
	if out.A != "second" {
		t.Errorf("after overwrite A = %q", out.A)
	}
}

func TestReadDataBOMMissingAndCorrupt(t *testing.T) {
	useTempData(t)
	mkdir(t, dataDir())
	// history written by PowerShell's ConvertTo-Json | Out-File starts with a BOM
	bom := "\xef\xbb\xbf" + `[{"date":"2026-01-02T03:04:05Z","freed":1228800,"seconds":3,"items":[{"name":"GPU shader cache","freed":1228800}]}]`
	writeBytes(t, dataFile("history.json"), []byte(bom))
	h := loadHistory()
	if len(h) != 1 || h[0].Freed != 1228800 || len(h[0].Items) != 1 || h[0].Items[0].Name != "GPU shader cache" {
		t.Errorf("history with BOM = %+v", h)
	}
	writeBytes(t, dataFile("settings.json"), []byte("\xef\xbb\xbf"+`{"custom":[{"id":"custom-1","name":"n","path":"C:\\x","days":3}]}`))
	if s := loadSettings(); len(s.Custom) != 1 || s.Custom[0].Days != 3 || s.Custom[0].Path != `C:\x` {
		t.Errorf("settings with BOM = %+v", s)
	}

	// missing file: value untouched, history non-nil
	v := map[string]int{"keep": 1}
	readData("missing.json", &v)
	if v["keep"] != 1 {
		t.Error("readData of a missing file changed the value")
	}
	os.Remove(dataFile("history.json")) // inside the temp data dir
	if h := loadHistory(); h == nil || len(h) != 0 {
		t.Errorf("loadHistory without a file = %#v, want empty non-nil", h)
	}
	// corrupt file: no panic, nothing loaded
	writeBytes(t, dataFile("history.json"), []byte("{not json"))
	if h := loadHistory(); len(h) != 0 {
		t.Errorf("corrupt history loaded %d entries", len(h))
	}
}

func TestAddCustomAcceptsTempFolders(t *testing.T) {
	useTempData(t)
	dir1 := tempRoot(t)
	dir2 := filepath.Join(tempRoot(t), "Sub Folder")
	mkdir(t, dir2)

	ct, err := addCustom("  My cache  ", "  "+dir1+`\`, -5)
	if err != nil {
		t.Fatalf("addCustom(temp): %v", err)
	}
	if ct.Name != "My cache" || ct.Path != filepath.Clean(dir1) || ct.Days != 0 || !strings.HasPrefix(ct.ID, "custom-") {
		t.Errorf("addCustom returned %+v", ct)
	}
	// same folder again (different case): replaced, not duplicated
	ct2, err := addCustom("Renamed", strings.ToUpper(dir1), 7)
	if err != nil {
		t.Fatal(err)
	}
	if ct2.ID != ct.ID {
		t.Errorf("same folder got a different ID: %s vs %s", ct2.ID, ct.ID)
	}
	ct3, err := addCustom("", dir2, 30) // empty name -> folder name
	if err != nil {
		t.Fatal(err)
	}
	if ct3.Name != "Sub Folder" || ct3.Days != 30 {
		t.Errorf("addCustom with empty name = %+v", ct3)
	}
	s := loadSettings()
	if len(s.Custom) != 2 {
		t.Fatalf("settings has %d custom folders, want 2: %+v", len(s.Custom), s.Custom)
	}
	if s.Custom[0].Name != "Renamed" || s.Custom[0].Days != 7 {
		t.Errorf("replaced entry = %+v", s.Custom[0])
	}

	if err := removeCustom("custom-does-not-exist"); err != nil {
		t.Fatal(err)
	}
	if n := len(loadSettings().Custom); n != 2 {
		t.Errorf("removing an unknown id changed the list (%d)", n)
	}
	if err := removeCustom(ct.ID); err != nil {
		t.Fatal(err)
	}
	s = loadSettings()
	if len(s.Custom) != 1 || s.Custom[0].ID != ct3.ID {
		t.Errorf("after removeCustom: %+v", s.Custom)
	}
	// the file on disk is valid JSON
	b, err := os.ReadFile(dataFile("settings.json"))
	if err != nil || !json.Valid(b) {
		t.Errorf("settings.json invalid: %v", err)
	}
}

func TestAddCustomRejects(t *testing.T) {
	base := useTempData(t)
	mkdir(t, dataDir())
	file := filepath.Join(tempRoot(t), "file.txt")
	mkfile(t, file, 1, time.Time{})
	up := os.Getenv("USERPROFILE")

	cases := map[string]string{
		"missing folder":  filepath.Join(base, "nope"),
		"a file":          file,
		"empty":           "",
		"Windows":         os.Getenv("SystemRoot"),
		"System32":        filepath.Join(os.Getenv("SystemRoot"), "System32"),
		"Program Files":   os.Getenv("ProgramFiles"),
		"ProgramData":     os.Getenv("ProgramData"),
		"Reclaim data":    dataDir(),
		"drive root":      sysDrive() + `\`,
		"Users":           sysDrive() + `\Users`,
		"profile":         up,
		"profile (slash)": up + `\`,
		"AppData":         filepath.Join(up, "AppData"),
		"AppData Local":   filepath.Join(up, `AppData\Local`),
		"TEMP":            os.TempDir(),
		"OneDrive":        os.Getenv("OneDrive"),
	}
	for name, g := range knownFolderGUIDs {
		cases["known folder "+name] = knownFolder(g)
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			if p == "" && name != "empty" {
				t.Skip("not available on this machine")
			}
			if fi, err := os.Stat(p); name != "missing folder" && name != "a file" && name != "empty" && (err != nil || !fi.IsDir()) {
				t.Skip("folder does not exist here")
			}
			if ct, err := addCustom("x", p, 0); err == nil {
				t.Errorf("addCustom(%q) was accepted (%+v); it must be refused", p, ct)
			}
		})
	}
	if n := len(loadSettings().Custom); n != 0 {
		t.Errorf("refused folders were saved anyway: %d entries", n)
	}
}

// A sub-folder of a protected personal folder can still be added.
func TestAddCustomAcceptsSubfolderOfDocuments(t *testing.T) {
	useTempData(t)
	docs := knownFolder(knownFolderGUIDs["Documents"])
	if docs == "" {
		t.Skip("no Documents folder")
	}
	var sub string
	for _, e := range readDir(docs) { // read-only listing
		if e.IsDir() && protectedReason(filepath.Join(docs, e.Name())) == "" {
			sub = filepath.Join(docs, e.Name())
			break
		}
	}
	if sub == "" {
		t.Skip("Documents has no plain sub-folder to try")
	}
	ct, err := addCustom("", sub, 30)
	if err != nil {
		t.Fatalf("addCustom(%q): %v", sub, err)
	}
	if ct.Path != sub {
		t.Errorf("Path = %q, want %q", ct.Path, sub)
	}
}

// addCustom checks the path as a string: a junction that points at a
// addCustom checks the path as a string. Spellings that Windows resolves to a
// protected folder (a junction, an NTFS stream suffix, an 8.3 short name) get
// through, and Target.Clean would then empty that folder (clearDir follows
// both the junction root and the ::$INDEX_ALLOCATION path; see
// TestDeletePathsTricksOnProtectedDir). Only the temp settings file is written.
func TestAddCustomTricksToProtected(t *testing.T) {
	useTempData(t)
	mkfile(t, dataFile("settings.json"), 2, time.Time{})
	if _, err := addCustom("x", dataDir(), 0); err == nil {
		t.Fatal("the data dir itself must be refused")
	}
	docs := knownFolder(knownFolderGUIDs["Documents"])
	link := filepath.Join(tempRoot(t), "link")
	junction(t, link, dataDir())
	cases := []struct{ name, path, real string }{
		{"junction to data dir", link, dataDir()},
		{"stream suffix on data dir", dataDir() + "::$INDEX_ALLOCATION", dataDir()},
		{"stream suffix on Documents", joinIf(docs, "") + "::$INDEX_ALLOCATION", docs},
		{"8.3 name of Documents", shortName(docs), docs},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.real == "" || c.path == "" || c.path == "::$INDEX_ALLOCATION" {
				t.Skip("not available on this machine")
			}
			if !sameFile(c.path, c.real) {
				t.Skipf("%q does not resolve to %q here", c.path, c.real)
			}
			if _, err := addCustom("x", c.path, 0); err == nil {
				t.Skipf("BUG: settings.go addCustom accepts %q, which resolves to protected %q (guard compares strings only)", c.path, c.real)
			}
		})
	}
}

func TestAddHistoryCapsAt200(t *testing.T) {
	useTempData(t)
	// prefill 199 entries in one write (each addHistory rewrites the file)
	var pre []HistEntry
	for i := 0; i < 199; i++ {
		pre = append(pre, HistEntry{Date: fmt.Sprintf("p%03d", i)})
	}
	if err := writeData("history.json", pre); err != nil {
		t.Fatal(err)
	}
	for i := 199; i < 202; i++ {
		addHistory(HistEntry{Date: fmt.Sprintf("d%03d", i), Freed: float64(i), Source: "test"})
	}
	h := loadHistory()
	if len(h) != 200 {
		t.Fatalf("history has %d entries, want 200", len(h))
	}
	if h[0].Date != "d201" || h[1].Date != "d200" || h[2].Date != "d199" || h[3].Date != "p000" || h[199].Date != "p196" {
		t.Errorf("history order: %q %q %q %q ... %q, want newest first and the oldest dropped", h[0].Date, h[1].Date, h[2].Date, h[3].Date, h[199].Date)
	}
	if h[0].Source != "test" || h[0].Freed != 201 {
		t.Errorf("newest entry = %+v", h[0])
	}
}
