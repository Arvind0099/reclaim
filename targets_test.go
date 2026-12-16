package main

// Tests for the list of cleanup items. The environment points to a temp
// folder, so buildTargets sees a made-up PC.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeProfile points every folder variable to a temp folder.
func fakeProfile(t *testing.T) (home, local, roaming string) {
	t.Helper()
	root := tempRoot(t)
	home = filepath.Join(root, "home")
	local, roaming = filepath.Join(home, `AppData\Local`), filepath.Join(home, `AppData\Roaming`)
	mkdir(t, local)
	mkdir(t, roaming)
	temp := filepath.Join(local, "Temp")
	mkdir(t, temp)
	for k, v := range map[string]string{"USERPROFILE": home, "LOCALAPPDATA": local, "APPDATA": roaming, "TEMP": temp, "TMP": temp,
		"GOPATH": "", "GOMODCACHE": "", "GOCACHE": "", "OneDrive": ""} {
		t.Setenv(k, v)
	}
	return home, local, roaming
}

func targetByID(t *testing.T, id string) *Target {
	t.Helper()
	for _, x := range buildTargets() {
		if x.ID == id {
			return x
		}
	}
	return nil
}

func TestTargetsAreAbsoluteAndUnique(t *testing.T) {
	fakeProfile(t)
	t.Setenv("ProgramData", "") // a missing variable must not produce relative paths
	seen := map[string]bool{}
	for _, x := range buildTargets() {
		if seen[x.ID] {
			t.Errorf("two items with id %s", x.ID)
		}
		seen[x.ID] = true
		for _, p := range x.Paths {
			if !filepath.IsAbs(p) || isDriveRoot(filepath.Clean(p)) {
				t.Errorf("%s: unsafe path %q", x.ID, p)
			}
		}
		if x.Risk != "safe" && x.Risk != "caution" && x.Risk != "data" {
			t.Errorf("%s: risk %q", x.ID, x.Risk)
		}
	}
}

// pnpm and deno keep more than caches in their folders.
func TestPackageManagersKeepTheirPrograms(t *testing.T) {
	_, local, _ := fakeProfile(t)
	keep := []string{`pnpm\pnpm.exe`, `pnpm\global\5\package.json`, `deno\location_data\x\local_storage`}
	gone := []string{`pnpm\store\v3\files\aa`, `deno\deps\https\x`, `deno\npm\y`}
	for _, p := range append(slices.Clone(keep), gone...) {
		mkfile(t, filepath.Join(local, p), 10, time.Time{})
	}
	var stop atomic.Bool
	n := 0
	for _, x := range buildTargets() {
		if slices.ContainsFunc(x.Paths, func(p string) bool {
			return inside(p, filepath.Join(local, "pnpm")) || inside(p, filepath.Join(local, "deno"))
		}) {
			mustBeTemp(t, local, x.Paths[0])
			for _, p := range x.Paths {
				if !under(p, local) {
					t.Fatalf("%s reaches %s", x.ID, p)
				}
			}
			x.Clean(&stop)
			n++
		}
	}
	if n != 2 {
		t.Fatalf("found %d items for pnpm and deno, want 2", n)
	}
	for _, p := range keep {
		mustExist(t, filepath.Join(local, p))
	}
	for _, p := range gone {
		mustNotExist(t, filepath.Join(local, p))
	}
}

func TestTempDirIsChecked(t *testing.T) {
	home, local, _ := fakeProfile(t)
	if tempDir() != filepath.Join(local, "Temp") {
		t.Errorf("tempDir = %q", tempDir())
	}
	for _, bad := range []string{"", "temp", `C:\`, home, local, filepath.Join(home, "projects"), `C:\Templates`, `D:\contemporary\art`, os.Getenv("SystemRoot")} {
		t.Setenv("TEMP", bad)
		if got := tempDir(); got != "" {
			t.Errorf("TEMP=%q gave %q, want nothing", bad, got)
		}
	}
	for _, good := range []string{`D:\Temp`, `D:\my-tmp`, filepath.Join(local, `Temp\2`)} {
		t.Setenv("TEMP", good)
		if tempDir() != good {
			t.Errorf("%s is a temp folder", good)
		}
	}
}

func TestGoEnv(t *testing.T) {
	home, _, roaming := fakeProfile(t)
	if got := targetByID(t, "dev-gomod"); got == nil || got.Paths[0] != filepath.Join(home, `go\pkg\mod`) {
		t.Errorf("default module cache: %+v", got)
	}
	mkdir(t, filepath.Join(roaming, "go"))
	writeBytes(t, filepath.Join(roaming, `go\env`), []byte("GOPATH=D:\\gopath;E:\\other\r\nGOCACHE=D:\\gocache\r\n"))
	if got := targetByID(t, "dev-gomod").Paths[0]; got != `D:\gopath\pkg\mod` {
		t.Errorf("GOPATH from the go env file: %s", got)
	}
	if got := targetByID(t, "dev-gobuild"); got != nil && got.Paths[0] != `D:\gocache` {
		t.Errorf("GOCACHE from the go env file: %s", got.Paths[0])
	}
	t.Setenv("GOMODCACHE", `E:\mods`)
	if got := targetByID(t, "dev-gomod").Paths[0]; got != `E:\mods` {
		t.Errorf("GOMODCACHE: %s", got)
	}
	t.Setenv("GOCACHE", "off")
	if goEnv("GOCACHE", "x") != "x" {
		t.Error("a value that is no path must be ignored")
	}
}

func TestOldVersionsKeepNewestOfEachProduct(t *testing.T) {
	base := tempRoot(t)
	for _, n := range []string{"AndroidStudio2023.1", "AndroidStudio2024.2", "AndroidStudio2024.10", "AndroidStudioPreview2024.1", "Chrome", "PyCharm2024.1", "PyCharm2023.3.1"} {
		mkdir(t, filepath.Join(base, n))
	}
	got := oldVersions(base, func(p string) bool { return strings.HasPrefix(p, "AndroidStudio") })
	if len(got) != 1 || len(got["AndroidStudio"]) != 2 || filepath.Base(got["AndroidStudio"][0]) != "AndroidStudio2024.2" {
		t.Errorf("old versions = %v (a preview is another product, 2024.10 is the newest)", got)
	}
	all := oldVersions(base, func(string) bool { return true })
	if len(all["PyCharm"]) != 1 || filepath.Base(all["PyCharm"][0]) != "PyCharm2023.3.1" || len(all["Chrome"]) != 0 {
		t.Errorf("all = %v", all)
	}
}

func TestOldExtensions(t *testing.T) {
	dir := tempRoot(t)
	for _, n := range []string{"ms.python-1.0.0", "ms.python-2.0.0", "ms.python-3.0.0", "solo.ext-1.0.0", "pin.ned-1.0.0", "pin.ned-2.0.0"} {
		mkdir(t, filepath.Join(dir, n))
	}
	list := filepath.Join(dir, "extensions.json")
	profile := filepath.Join(dir, "profile.json")
	writeBytes(t, list, []byte(`[{"relativeLocation":"ms.python-2.0.0"},{"location":{"path":"/c:/x/pin.ned-1.0.0"}}]`))
	writeBytes(t, profile, []byte(`[{"relativeLocation":"ms.python-3.0.0"}]`))
	var names []string
	for _, p := range oldExtensions(dir, activeExtensions(list, profile, filepath.Join(dir, "missing.json"))) {
		names = append(names, filepath.Base(p))
	}
	if want := []string{"ms.python-1.0.0", "pin.ned-2.0.0"}; !eq(names, want) {
		t.Errorf("outdated = %v, want %v (a pinned old version and one used by a profile stay)", names, want)
	}
	if activeExtensions(filepath.Join(dir, "missing.json")) != nil {
		t.Error("no list should give nil")
	}
	if n := len(oldExtensions(dir, nil)); n != 3 { // keeps the newest folder of each
		t.Errorf("without a list: %d outdated, want 3", n)
	}
}

func TestTargetSizeAndCleanAgree(t *testing.T) {
	useTempData(t)
	root := tempRoot(t)
	mkfile(t, filepath.Join(root, `cache\a`), 100, time.Time{})
	mkfile(t, filepath.Join(root, `cache\keep\b`), 50, time.Time{})
	mkfile(t, filepath.Join(root, `real\c`), 70, time.Time{})
	mkfile(t, filepath.Join(root, "MEMORY.DMP"), 30, time.Time{})
	junction(t, filepath.Join(root, "linked"), filepath.Join(root, "real"))
	if err := addProtected(filepath.Join(root, `cache\keep`)); err != nil {
		t.Fatal(err)
	}
	x := &Target{Paths: []string{filepath.Join(root, "cache"), filepath.Join(root, "linked"), filepath.Join(root, "MEMORY.DMP")}}
	mustBeTemp(t, root, x.Paths...)
	if got := x.Size(); got != 130 {
		t.Errorf("Size = %d, want 130 (no protected folder, no linked folder)", got)
	}
	var stop atomic.Bool
	x.Clean(&stop)
	if got := x.Size(); got != 0 {
		t.Errorf("after Clean: %d", got)
	}
	mustExist(t, filepath.Join(root, "cache"))
	mustExist(t, filepath.Join(root, `cache\keep\b`))
	mustExist(t, filepath.Join(root, `real\c`))
	mustNotExist(t, filepath.Join(root, `cache\a`))
	mustNotExist(t, filepath.Join(root, "MEMORY.DMP"))
}
