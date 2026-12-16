package main

// The list of things Reclaim can clean. The browser only ever sends an
// item ID; the paths below are the only ones the Cleanup tab can touch.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Target struct {
	ID, Cat, Name, Note, Risk string
	Paths                     []string
	Admin, Whole, Bin         bool
	AgeDays                   int
	Filter                    string
	Procs                     []string
}

func (t *Target) age() time.Duration { return time.Duration(t.AgeDays) * 24 * time.Hour }

// Size measures the target, all paths in parallel. Folders the user protected
// are left out, because Clean leaves them alone too.
func (t *Target) Size() int64 {
	if t.Bin { // every drive's Recycle Bin (only your own part without admin)
		var s int64
		for _, d := range listDrives() {
			bin := d.Root + `$Recycle.Bin`
			for _, e := range readDir(bin) {
				s += sizeOf(filepath.Join(bin, e.Name()), 0, "")
			}
		}
		return s
	}
	o := walkOpts{par: walkPar, skip: protectSkip()}
	var total atomic.Int64
	var wg sync.WaitGroup
	for _, p := range t.Paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if p, ok := t.resolve(p, o.skip); ok {
				total.Add(sizeWith(p, t.age(), t.Filter, o))
			}
		}()
	}
	wg.Wait()
	return total.Load()
}

// resolve returns p the way Windows does (no short 8.3 names, no junctions on
// the way to it), because skip compares it with the folders the user
// protected. ok is false if p can't be resolved, so can't be compared.
func (t *Target) resolve(p string, skip func(string) bool) (string, bool) {
	if skip == nil || isLink(p) { // a link itself is never followed
		return p, true
	}
	return realPath(p)
}

// Clean deletes what the target describes. stop (may be nil) ends it early.
func (t *Target) Clean(stop *atomic.Bool) {
	if t.Bin {
		emptyRecycleBin()
		return
	}
	s := sweeper{skip: protectSkip(), stop: stop}
	var wg sync.WaitGroup
	for _, p := range t.Paths {
		if !exists(p) || isLink(p) { // a linked folder measures 0 and is left alone
			continue
		}
		p, ok := t.resolve(p, s.skip)
		if !ok || s.skips(p) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch {
			case t.Whole:
				s.tree(p)
			case t.Filter != "":
				for _, e := range readDir(p) {
					f := filepath.Join(p, e.Name())
					if ok, _ := filepath.Match(t.Filter, e.Name()); ok && !e.dir && !e.link && !s.skips(f) {
						removeFile(f)
					}
				}
			case !isDir(p): // a single file such as MEMORY.DMP
				removeFile(p)
			case t.AgeDays > 0:
				s.older(p, t.age())
			default:
				s.clear(p)
			}
		}()
	}
	wg.Wait()
}

var verRe = regexp.MustCompile(`-\d+\.\d+\.\d+.*$`)

func subdirs(dir string) []Entry {
	var out []Entry
	for _, e := range readDir(dir) {
		if e.IsDir() {
			out = append(out, e)
		}
	}
	return out
}

func modTime(p string) time.Time {
	if fi, err := os.Stat(p); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}

// versionKey turns a version into numbers that versionLess can compare. A
// pre-release part ("3.4.9-beta2") follows as -1 and its letters and numbers,
// so it sorts below 3.4.9 and above 3.4.9-beta1. nil if s isn't a version.
func versionKey(s string) []int {
	var out []int
	number := func() (n int, ok bool) {
		for s != "" && s[0] >= '0' && s[0] <= '9' && n < 1<<40 {
			n, s, ok = n*10+int(s[0]-'0'), s[1:], true
		}
		return n, ok
	}
	for {
		n, ok := number()
		if !ok {
			break
		}
		out = append(out, n)
		if len(s) < 2 || s[0] != '.' || s[1] < '0' || s[1] > '9' {
			break
		}
		s = s[1:]
	}
	s, _, _ = strings.Cut(strings.ToLower(s), "+") // build data says nothing about the order
	if len(out) == 0 || strings.Trim(s, ".-_ ") == "" {
		return out
	}
	out = append(out, -1)
	for s != "" {
		if n, ok := number(); ok {
			out = append(out, n)
			continue
		}
		if c := s[0]; c >= 'a' && c <= 'z' {
			out = append(out, int(c))
		}
		s = s[1:]
	}
	return out
}

// versionLess compares two keys; missing parts count as 0 (1.2 is 1.2.0).
func versionLess(a, b []int) bool {
	for i := 0; i < max(len(a), len(b)); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// olderVersions returns every name but the newest, and the newest. It returns
// nothing when that can't be told for sure: an unreadable version, or two
// names for the same one.
func olderVersions(names []string, ver func(name string) string) (old []string, newest string) {
	names = slices.Clone(names)
	for _, n := range names {
		if versionKey(ver(n)) == nil {
			return nil, ""
		}
	}
	less := func(a, b string) bool { return versionLess(versionKey(ver(a)), versionKey(ver(b))) }
	sort.SliceStable(names, func(i, j int) bool { return less(names[j], names[i]) })
	if len(names) < 2 || !less(names[1], names[0]) {
		return nil, ""
	}
	return names[1:], names[0]
}

func titleCase(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

func isDir(p string) bool { fi, err := os.Lstat(p); return err == nil && fi.IsDir() }

var tempName = regexp.MustCompile(`(?i)(^|[^a-z])(temp|tmp)([^a-z]|$)`)

// tempDir returns the user's temp folder, or "" when %TEMP% points somewhere
// that isn't clearly a temp folder. It must never sweep a drive or a project
// folder because of an odd environment variable.
func tempDir() string {
	p := os.Getenv("TEMP")
	if !filepath.IsAbs(p) {
		return ""
	}
	p = filepath.Clean(p)
	// the folder or its parent must be called temp: remote sessions use Temp\2
	if isDriveRoot(p) || !tempName.MatchString(filepath.Base(p)) && !tempName.MatchString(filepath.Base(filepath.Dir(p))) {
		return ""
	}
	for _, d := range append(systemDirs(), exactProtected()...) {
		if d != "" && inside(d, p) { // it holds a profile or program folder
			return ""
		}
	}
	return p
}

// goEnv reads a Go setting the way the go command does: environment first,
// then the file written by "go env -w".
func goEnv(key, def string) string {
	v := os.Getenv(key)
	if v == "" {
		b, _ := os.ReadFile(filepath.Join(os.Getenv("APPDATA"), `go\env`))
		for _, ln := range strings.Split(string(b), "\n") {
			if k, x, ok := strings.Cut(strings.TrimSpace(ln), "="); ok && k == key {
				v = x
			}
		}
	}
	if !filepath.IsAbs(v) {
		return def
	}
	return filepath.Clean(v)
}

// splitVersion splits "AndroidStudioPreview2024.1" into its product name and version.
func splitVersion(name string) (product, ver string) {
	product = strings.TrimRightFunc(name, func(r rune) bool { return r == '.' || (r >= '0' && r <= '9') })
	return product, strings.TrimPrefix(name[len(product):], ".")
}

// oldVersions groups the version folders in base by product and returns the
// ones that are not the newest of their product.
func oldVersions(base string, want func(product string) bool) map[string][]string {
	by := map[string][]string{}
	for _, e := range subdirs(base) {
		if product, ver := splitVersion(e.Name()); product != "" && ver != "" && want(product) {
			by[product] = append(by[product], e.Name())
		}
	}
	out := map[string][]string{}
	for product, names := range by {
		old, _ := olderVersions(names, func(n string) string { _, v := splitVersion(n); return v })
		for _, n := range old {
			out[product] = append(out[product], filepath.Join(base, n))
		}
	}
	return out
}

// activeExtensions returns the extension folders an editor really uses,
// according to its extensions.json files (nil if none could be read).
func activeExtensions(files ...string) map[string]bool {
	var out map[string]bool
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var list []struct {
			Rel string `json:"relativeLocation"`
			Loc struct {
				Path string `json:"path"`
			} `json:"location"`
		}
		if json.Unmarshal(b, &list) != nil {
			continue
		}
		if out == nil {
			out = map[string]bool{}
		}
		for _, x := range list {
			n := x.Rel
			if n == "" {
				n = x.Loc.Path[strings.LastIndexByte(x.Loc.Path, '/')+1:]
			}
			out[strings.ToLower(n)] = true
		}
	}
	return out
}

// oldExtensions returns outdated extension folders in dir. A folder the editor
// still uses is always kept, even if a newer one exists (pinned versions).
func oldExtensions(dir string, active map[string]bool) []string {
	groups := map[string][]string{}
	for _, e := range subdirs(dir) {
		if verRe.MatchString(e.Name()) {
			k := strings.ToLower(verRe.ReplaceAllString(e.Name(), ""))
			groups[k] = append(groups[k], filepath.Join(dir, e.Name()))
		}
	}
	var old []string
	for _, g := range groups {
		if len(g) < 2 {
			continue
		}
		var unused []string
		for _, p := range g {
			if !active[strings.ToLower(filepath.Base(p))] {
				unused = append(unused, p)
			}
		}
		if len(unused) == len(g) { // not listed: keep the most recently installed one
			sort.Slice(g, func(a, b int) bool { return modTime(g[a]).After(modTime(g[b])) })
			unused = g[1:]
		}
		old = append(old, unused...)
	}
	sort.Strings(old)
	return old
}

func buildTargets() []*Target {
	L, R, U := os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA"), os.Getenv("USERPROFILE")
	win, pd, sd := os.Getenv("SystemRoot"), os.Getenv("ProgramData"), systemDrive()+`:\`
	var list []*Target
	add := func(t Target) {
		// A missing environment variable makes a path relative: never use those.
		t.Paths = slices.DeleteFunc(t.Paths, func(p string) bool { return !filepath.IsAbs(p) || isDriveRoot(filepath.Clean(p)) })
		if len(t.Paths) > 0 || t.Bin {
			list = append(list, &t)
		}
	}
	j := filepath.Join

	// Windows
	add(Target{ID: "win-temp", Cat: "Windows", Name: "User temp files", Paths: []string{tempDir()}, AgeDays: 1, Risk: "safe", Note: "Temp files older than 1 day. Anything recent or in use is kept."})
	add(Target{ID: "win-systemp", Cat: "Windows", Name: "Windows temp files", Paths: []string{j(win, "Temp")}, AgeDays: 1, Admin: true, Risk: "safe", Note: "System temp files older than 1 day."})
	add(Target{ID: "win-update", Cat: "Windows", Name: "Windows Update downloads", Paths: []string{j(win, `SoftwareDistribution\Download`)}, Admin: true, Risk: "safe", Note: "Setup files for updates that are already installed."})
	add(Target{ID: "win-do", Cat: "Windows", Name: "Delivery Optimization cache", Paths: []string{j(win, `ServiceProfiles\NetworkService\AppData\Local\Microsoft\Windows\DeliveryOptimization\Cache`)}, Admin: true, Risk: "safe", Note: "Update pieces shared with other PCs."})
	add(Target{ID: "win-wer", Cat: "Windows", Name: "Error reports", Paths: []string{j(L, `Microsoft\Windows\WER\ReportArchive`), j(L, `Microsoft\Windows\WER\ReportQueue`), j(pd, `Microsoft\Windows\WER\ReportArchive`), j(pd, `Microsoft\Windows\WER\ReportQueue`)}, Risk: "safe", Note: "Old crash reports (system ones need admin)."})
	add(Target{ID: "win-dumps", Cat: "Windows", Name: "App crash dumps", Paths: []string{j(L, "CrashDumps")}, Risk: "safe", Note: "Memory dumps written when apps crash."})
	add(Target{ID: "win-memdumps", Cat: "Windows", Name: "Windows crash dumps", Paths: []string{j(win, "MEMORY.DMP"), j(win, "Minidump"), j(win, "LiveKernelReports")}, Admin: true, Risk: "caution", Note: "Memory dumps from blue screens and driver hangs. Keep them if you are still troubleshooting a crash."})
	add(Target{ID: "win-thumbs", Cat: "Windows", Name: "Thumbnail cache", Paths: []string{j(L, `Microsoft\Windows\Explorer`)}, Filter: "thumbcache_*.db", Risk: "safe", Note: "Explorer rebuilds thumbnails automatically."})
	add(Target{ID: "win-inet", Cat: "Windows", Name: "Internet cache", Paths: []string{j(L, `Microsoft\Windows\INetCache\IE`), j(L, `Microsoft\Windows\INetCache\Low`)}, Risk: "safe", Note: "Cache used by Windows web components."}) // not all of INetCache: Outlook keeps opened attachments in Content.Outlook
	add(Target{ID: "win-shader", Cat: "Windows", Name: "GPU shader cache", Paths: []string{j(L, "D3DSCache"), j(L, `NVIDIA\DXCache`), j(L, `NVIDIA\GLCache`), j(L, `AMD\DxCache`), j(L, `AMD\DxcCache`), j(L, `Intel\ShaderCache`)}, Risk: "safe", Note: "Rebuilt automatically; games may stutter briefly once."})
	add(Target{ID: "win-cbs", Cat: "Windows", Name: "Windows servicing logs", Paths: []string{j(win, `Logs\CBS`), j(win, `Logs\DISM`)}, AgeDays: 7, Admin: true, Risk: "safe", Note: "Old CBS/DISM log files and log archives. The current log is kept."})
	add(Target{ID: "win-onedrive", Cat: "Windows", Name: "OneDrive logs", Paths: []string{j(L, `Microsoft\OneDrive\logs`)}, AgeDays: 7, Risk: "safe", Note: "Sync log files older than 7 days. Your files and settings are not touched."})
	add(Target{ID: "win-bin", Cat: "Windows", Name: "Recycle Bin (all drives)", Bin: true, Risk: "caution", Note: "Permanently deletes everything in the Recycle Bin on every drive."})
	add(Target{ID: "gpu-installers", Cat: "Windows", Name: "Graphics driver installer leftovers", Paths: []string{j(sd, "NVIDIA"), j(sd, "AMD"), j(pd, `NVIDIA Corporation\Downloader`)}, Risk: "safe", Note: "Extracted NVIDIA/AMD driver setup files. The installed driver is not affected."})

	// Browsers: caches of every profile
	for _, b := range []struct{ id, name, ud, proc string }{
		{"chrome", "Chrome", j(L, `Google\Chrome\User Data`), "chrome"},
		{"edge", "Edge", j(L, `Microsoft\Edge\User Data`), "msedge"},
		{"brave", "Brave", j(L, `BraveSoftware\Brave-Browser\User Data`), "brave"},
		{"vivaldi", "Vivaldi", j(L, `Vivaldi\User Data`), "vivaldi"},
	} {
		if !exists(b.ud) {
			continue
		}
		ps := []string{j(b.ud, "GrShaderCache"), j(b.ud, "ShaderCache"), j(b.ud, `Crashpad\reports`)}
		for _, prof := range subdirs(b.ud) {
			if prof.Name() == "Default" || strings.HasPrefix(prof.Name(), "Profile ") {
				for _, s := range []string{"Cache", "Code Cache", "GPUCache", `Service Worker\CacheStorage`, `Service Worker\ScriptCache`} {
					ps = append(ps, j(b.ud, prof.Name(), s))
				}
			}
		}
		add(Target{ID: b.id + "-cache", Cat: "Browsers", Name: b.name + " cache", Paths: ps, Procs: []string{b.proc}, Risk: "safe", Note: "Cached web files for every profile. Logins, history and bookmarks are kept."})
	}
	var opera []string
	for _, p := range []string{"Opera Stable", "Opera GX Stable"} {
		for _, base := range []string{j(L, "Opera Software", p), j(R, "Opera Software", p)} {
			if exists(base) {
				for _, s := range []string{"Cache", "Code Cache", "GPUCache", "System Cache", `Service Worker\CacheStorage`, `Service Worker\ScriptCache`} {
					opera = append(opera, j(base, s), j(base, "Default", s))
				}
			}
		}
	}
	if len(opera) > 0 {
		add(Target{ID: "opera-cache", Cat: "Browsers", Name: "Opera cache", Paths: opera, Procs: []string{"opera"}, Risk: "safe", Note: "Cached web files of Opera and Opera GX. Logins, history and bookmarks are kept."})
	}
	var ff []string
	for _, p := range subdirs(j(L, `Mozilla\Firefox\Profiles`)) {
		ff = append(ff, j(L, `Mozilla\Firefox\Profiles`, p.Name(), "cache2"))
	}
	if len(ff) > 0 {
		add(Target{ID: "firefox-cache", Cat: "Browsers", Name: "Firefox cache", Paths: ff, Procs: []string{"firefox"}, Risk: "safe", Note: "Cached web files. Logins and history are kept."})
	}

	// Local AI model stores (only shown when present). Desktop AI apps built on
	// Electron are picked up by the automatic app-cache detection below.
	if ol := j(U, `.ollama\models`); exists(ol) {
		add(Target{ID: "ollama-models", Cat: "AI apps", Name: "Ollama models", Paths: []string{ol}, Procs: []string{"ollama"}, Risk: "data", Note: "Downloaded local AI models. They must be pulled again to use them."})
	}
	if hf := j(U, `.cache\huggingface`); exists(hf) {
		add(Target{ID: "hf-cache", Cat: "AI apps", Name: "Hugging Face cache", Paths: []string{hf}, Risk: "caution", Note: "Downloaded models and datasets. They download again when a program needs them."})
	}

	// Editors
	for _, ed := range []struct{ id, name, data, ext, proc string }{
		{"vscode", "VS Code", j(R, "Code"), j(U, `.vscode\extensions`), "code"},
		{"cursor", "Cursor", j(R, "Cursor"), j(U, `.cursor\extensions`), "cursor"},
		{"windsurf", "Windsurf", j(R, "Windsurf"), j(U, `.windsurf\extensions`), "windsurf"},
	} {
		if !exists(ed.data) {
			continue
		}
		d := ed.data
		add(Target{ID: ed.id + "-cache", Cat: "Editors", Name: ed.name + " cache & logs", Paths: []string{j(d, "Cache"), j(d, "Code Cache"), j(d, "CachedData"), j(d, "CachedExtensionVSIXs"), j(d, "CachedProfilesData"), j(d, "GPUCache"), j(d, "Crashpad"), j(d, "logs")}, Procs: []string{ed.proc}, Risk: "safe", Note: "Rebuilt automatically. Settings and extensions are kept."})
		add(Target{ID: ed.id + "-ws", Cat: "Editors", Name: ed.name + " workspace history", Paths: []string{j(d, `User\workspaceStorage`), j(d, `User\History`)}, Procs: []string{ed.proc}, Risk: "caution", Note: "Per-project UI state and local file history. Settings are kept."})
		lists := []string{j(ed.ext, "extensions.json")}
		for _, prof := range subdirs(j(d, `User\profiles`)) {
			lists = append(lists, j(d, `User\profiles`, prof.Name(), "extensions.json"))
		}
		old := oldExtensions(ed.ext, activeExtensions(lists...))
		if len(old) > 0 {
			add(Target{ID: ed.id + "-oldext", Cat: "Editors", Name: ed.name + " old extension versions", Paths: old, Whole: true, Procs: []string{ed.proc}, Risk: "safe", Note: fmt.Sprintf("%d outdated extension folders. The versions in use are kept.", len(old))})
		}
	}

	// Developer caches
	dev := func(id, name, note, risk string, paths ...string) {
		add(Target{ID: id, Cat: "Developer caches", Name: name, Paths: paths, Risk: risk, Note: note})
	}
	dev("dev-npm", "npm cache", "Packages are downloaded again when needed.", "safe", j(L, "npm-cache"))
	dev("dev-pnpm", "pnpm store", "Packages are downloaded again when needed. Files that your projects still use are shared with them, so less space may be freed than shown.", "safe", j(L, `pnpm\store`), j(L, "pnpm-store"), j(L, "pnpm-cache")) // not all of pnpm: pnpm itself and global packages live there
	dev("dev-yarn", "Yarn cache", "Packages are downloaded again when needed.", "safe", j(L, `Yarn\Cache`))
	dev("dev-pip", "pip cache", "Packages are downloaded again when needed.", "safe", j(L, `pip\cache`))
	dev("dev-uv", "uv cache", "Packages are downloaded again when needed. Files that your projects still use are shared with them, so less space may be freed than shown.", "safe", j(L, `uv\cache`))
	dev("dev-gobuild", "Go build cache", "Rebuilt on the next go build.", "safe", goEnv("GOCACHE", j(L, "go-build")))
	add(Target{ID: "dev-gomod", Cat: "Developer caches", Name: "Go module cache", Paths: []string{goEnv("GOMODCACHE", j(filepath.SplitList(goEnv("GOPATH", j(U, "go")))[0], `pkg\mod`))}, Risk: "caution", Note: "Modules are downloaded again on the next build (needs internet)."})
	add(Target{ID: "dev-gradle", Cat: "Developer caches", Name: "Gradle cache", Paths: []string{j(U, `.gradle\caches`)}, Procs: []string{"studio64", "java"}, Risk: "safe", Note: "Downloaded again on the next Gradle build. Close Android Studio first."})
	dev("dev-maven", "Maven repository", "Downloaded again on the next build (needs internet).", "caution", j(U, `.m2\repository`))
	dev("dev-nuget", "NuGet packages", "Downloaded again on the next restore (needs internet).", "caution", j(U, `.nuget\packages`))
	dev("dev-cargo", "Cargo registry cache", "Crates are downloaded again when needed.", "safe", j(U, `.cargo\registry\cache`))
	dev("dev-jadx", "JADX decompile cache", "Rebuilt when you reopen a project.", "safe", j(L, `skylot\jadx\cache`))
	dev("dev-bun", "Bun cache", "Packages are downloaded again when needed.", "safe", j(U, `.bun\install\cache`))
	dev("dev-deno", "Deno cache", "Modules are downloaded again when needed.", "safe", j(L, `deno\deps`), j(L, `deno\gen`), j(L, `deno\npm`), j(L, `deno\remote`), j(L, `deno\registries`)) // not location_data: that is app data
	dev("dev-composer", "Composer cache", "Packages are downloaded again when needed.", "safe", j(L, `Composer`))
	dev("dev-pub", "Dart / Flutter pub cache", "Packages are downloaded again on the next 'pub get' (needs internet).", "caution", j(L, `Pub\Cache`))
	dev("dev-java", "Java Web Start cache", "Rebuilt automatically.", "safe", j(U, `AppData\LocalLow\Sun\Java\Deployment\cache`))
	dev("dev-testbrowsers", "Test browsers (Playwright, Puppeteer, Cypress)", "Browsers downloaded for automated tests. They download again when a project needs them.", "caution", j(L, "ms-playwright"), j(U, `.cache\puppeteer`), j(L, `Cypress\Cache`))
	dev("dev-vcpkg", "vcpkg binary cache", "Libraries are rebuilt when needed.", "safe", j(L, `vcpkg\archives`))
	dev("dev-precommit", "pre-commit environments", "Rebuilt on the next commit.", "safe", j(U, `.cache\pre-commit`))
	dev("dev-electron", "Electron / node-gyp downloads", "Build tool downloads, fetched again when needed.", "safe", j(L, `electron\Cache`), j(L, `electron-builder\Cache`), j(L, "node-gyp"))

	// Android
	avdRoot := os.Getenv("ANDROID_AVD_HOME")
	if avdRoot == "" {
		avdRoot = j(U, `.android\avd`)
	}
	emu := []string{"qemu-system-x86_64", "qemu-system-aarch64", "emulator", "studio64"}
	var avds []Entry
	for _, e := range subdirs(avdRoot) {
		if strings.HasSuffix(e.Name(), ".avd") {
			avds = append(avds, e)
		}
	}
	if len(avds) > 0 {
		var snaps []string
		for _, a := range avds {
			snaps = append(snaps, j(avdRoot, a.Name(), `snapshots\default_boot`)) // the others were saved by the user
		}
		add(Target{ID: "android-snap", Cat: "Android", Name: "Emulator quick-boot snapshots", Paths: snaps, Procs: emu, Risk: "safe", Note: "Emulators cold-boot once next time. Apps and data inside them, and snapshots you saved yourself, are kept. Close the emulator first."})
		for _, a := range avds {
			n := strings.TrimSuffix(a.Name(), ".avd")
			add(Target{ID: "avd-" + n, Cat: "Android", Name: "Emulator: " + strings.ReplaceAll(n, "_", " "), Paths: []string{j(avdRoot, a.Name()), j(avdRoot, n+".ini")}, Whole: true, Procs: emu, Risk: "data",
				Note: "Deletes this virtual phone, its snapshots and everything installed on it. Last used " + modTime(j(avdRoot, a.Name())).Format("2 Jan 2006") + "."})
		}
	}
	add(Target{ID: "android-cache", Cat: "Android", Name: "Android tools cache", Paths: []string{j(U, `.android\cache`)}, Risk: "safe", Note: "Rebuilt automatically."})
	for _, x := range []struct{ id, base, name, risk, note string }{
		{"android-oldstudio", j(L, "Google"), "Old Android Studio caches", "safe", "Caches and logs of older Android Studio versions. The newest version is kept."},
		{"android-oldstudio-settings", j(R, "Google"), "Old Android Studio settings", "caution", "Settings and plugins of older Android Studio versions. The newest version is kept."},
	} {
		var old []string
		for _, dirs := range oldVersions(x.base, func(p string) bool { return strings.HasPrefix(p, "AndroidStudio") }) {
			old = append(old, dirs...)
		}
		if len(old) > 0 {
			sort.Strings(old)
			add(Target{ID: x.id, Cat: "Android", Name: x.name, Paths: old, Whole: true, Procs: []string{"studio64"}, Risk: x.risk, Note: x.note})
		}
	}

	// Apps
	add(Target{ID: "app-reqable", Cat: "Apps", Name: "Reqable captures", Paths: []string{j(R, `Reqable\capture`)}, Procs: []string{"reqable"}, Risk: "data", Note: "Saved network captures are deleted."})
	add(Target{ID: "app-idm", Cat: "Apps", Name: "IDM temp download parts", Paths: []string{j(R, `IDM\DwnlData`)}, Procs: []string{"idman"}, Risk: "caution", Note: "Unfinished downloads must restart."})
	add(Target{ID: "app-telegram", Cat: "Apps", Name: "Telegram media cache", Paths: []string{j(R, `Telegram Desktop\tdata\user_data`), j(R, `Telegram Desktop\tdata\emoji`)}, Procs: []string{"telegram"}, Risk: "safe", Note: "Media downloads again when you open it."})
	add(Target{ID: "app-discord", Cat: "Apps", Name: "Discord cache", Paths: []string{j(R, `discord\Cache`), j(R, `discord\Code Cache`), j(R, `discord\GPUCache`)}, Procs: []string{"discord"}, Risk: "safe", Note: "Rebuilt automatically."})
	add(Target{ID: "app-spotify", Cat: "Apps", Name: "Spotify cache", Paths: []string{j(L, `Spotify\Storage`), j(L, `Spotify\Data`)}, Procs: []string{"spotify"}, Risk: "caution", Note: "Music streams again; offline songs may need re-downloading."})
	add(Target{ID: "app-teams", Cat: "Apps", Name: "Microsoft Teams cache", Paths: []string{
		j(L, `Packages\MSTeams_8wekyb3d8bbwe\LocalCache\Microsoft\MSTeams\EBWebView\Default\Cache`), j(L, `Packages\MSTeams_8wekyb3d8bbwe\LocalCache\Microsoft\MSTeams\EBWebView\Default\Code Cache`),
		j(L, `Packages\MSTeams_8wekyb3d8bbwe\LocalCache\Microsoft\MSTeams\EBWebView\Default\GPUCache`), j(L, `Packages\MSTeams_8wekyb3d8bbwe\LocalCache\Microsoft\MSTeams\EBWebView\Default\Service Worker\CacheStorage`)},
		Procs: []string{"ms-teams"}, Risk: "safe", Note: "Rebuilt automatically. Chats and sign-in are kept."})
	add(Target{ID: "app-adobe", Cat: "Apps", Name: "Adobe media cache", Paths: []string{j(R, `Adobe\Common\Media Cache Files`), j(R, `Adobe\Common\Media Cache`), j(R, `Adobe\Common\Peak Files`)},
		Procs: []string{"adobe premiere pro", "afterfx", "adobe audition"}, Risk: "safe", Note: "Preview files of Premiere Pro, After Effects and Audition. Rebuilt when you open a project."})
	var epic []string
	for _, e := range subdirs(j(L, `EpicGamesLauncher\Saved`)) {
		if strings.HasPrefix(strings.ToLower(e.Name()), "webcache") {
			epic = append(epic, j(L, `EpicGamesLauncher\Saved`, e.Name()))
		}
	}
	add(Target{ID: "app-epic", Cat: "Apps", Name: "Epic Games Launcher web cache", Paths: epic, Procs: []string{"epicgameslauncher"}, Risk: "safe", Note: "Store page cache. Games and sign-in are kept."})
	if steam := j(os.Getenv("ProgramFiles(x86)"), "Steam"); exists(steam) {
		add(Target{ID: "app-steam", Cat: "Apps", Name: "Steam web & shader caches", Paths: []string{j(L, `Steam\htmlcache`), j(steam, `appcache\httpcache`), j(steam, `steamapps\shadercache`), j(steam, "dumps"), j(steam, "logs")}, Procs: []string{"steam"}, Risk: "safe", Note: "Store page cache, crash dumps and pre-compiled shaders. Games re-compile shaders on next launch."})
	}
	var updaters []string
	for _, e := range subdirs(L) {
		if strings.HasSuffix(strings.ToLower(e.Name()), "-updater") {
			updaters = append(updaters, j(L, e.Name()))
		}
	}
	if len(updaters) > 0 {
		add(Target{ID: "app-updaters", Cat: "Apps", Name: "Downloaded app updates", Paths: updaters, Risk: "safe", Note: fmt.Sprintf("Installer files left behind by %d self-updating apps.", len(updaters))})
	}

	// Chromium/Electron apps detected automatically (Slack, Teams, Notion, Figma, Postman, ...)
	covered := map[string]bool{"code": true, "cursor": true, "windsurf": true, "discord": true, "google": true, "microsoft": true,
		"bravesoftware": true, "mozilla": true, "spotify": true, "telegram desktop": true, "npm-cache": true, "steam": true, "packages": true, "vivaldi": true, "opera software": true}
	chromium := []string{"Cache", "Code Cache", "GPUCache", "DawnCache", "DawnGraphiteCache", "DawnWebGPUCache", "GrShaderCache", "ShaderCache", `Service Worker\CacheStorage`, `Service Worker\ScriptCache`, `Crashpad\reports`}
	seen := map[string]bool{}
	detect := func(dir, label string) {
		if !exists(j(dir, "Code Cache")) && !exists(j(dir, "GPUCache")) {
			return
		}
		var ps []string
		for _, c := range chromium {
			ps = append(ps, j(dir, c))
		}
		id := "auto-" + strings.ToLower(strings.NewReplacer(" ", "-", `\`, "-").Replace(label))
		if seen[id] {
			return
		}
		seen[id] = true
		add(Target{ID: id, Cat: "App caches", Name: label + " cache", Paths: ps, Procs: []string{strings.ToLower(strings.ReplaceAll(filepath.Base(dir), " ", ""))}, Risk: "safe", Note: "Web cache of this app (detected automatically). Rebuilt when the app runs; your data is kept."})
	}
	for _, base := range []string{R, L} {
		for _, app := range subdirs(base) {
			if covered[strings.ToLower(app.Name())] {
				continue
			}
			dir := j(base, app.Name())
			detect(dir, app.Name())
			for _, sub := range subdirs(dir) { // Vendor\App layout
				detect(j(dir, sub.Name()), app.Name()+" "+sub.Name())
			}
		}
	}
	for _, sub := range []string{`Microsoft\Teams`, `Microsoft\Edge WebView`} { // known Microsoft Electron apps
		detect(j(R, sub), strings.ReplaceAll(sub, `\`, " "))
	}

	// Old JetBrains IDE versions. Local = caches and logs, Roaming = settings and plugins.
	for _, x := range []struct{ base, suffix, what, risk, note string }{
		{j(L, "JetBrains"), "", "old caches", "safe", "Caches and logs of older %s versions. The newest version is kept."},
		{j(R, "JetBrains"), "-roaming", "old settings", "caution", "Settings and plugins of older %s versions. The newest version is kept."},
	} {
		for prod, old := range oldVersions(x.base, func(string) bool { return true }) {
			add(Target{ID: "old-jb-" + strings.ToLower(prod) + x.suffix, Cat: "Old app versions", Name: "JetBrains " + prod + " " + x.what, Paths: old, Whole: true, Risk: x.risk, Note: fmt.Sprintf(x.note, prod)})
		}
	}

	// Your own folders (added in the app)
	for _, c := range loadSettings().Custom {
		if customReason(c.Path, c.Days) != "" {
			continue // re-checked every scan, in case settings.json was edited by hand
		}
		t := Target{ID: c.ID, Cat: "Custom", Name: c.Name, Paths: []string{c.Path}, AgeDays: c.Days, Risk: "data", Note: "Everything inside " + c.Path}
		if c.Days > 0 {
			t.Risk, t.Note = "caution", fmt.Sprintf("Files in %s not changed or added for %d days", c.Path, c.Days)
		}
		add(t)
	}

	// Old versions kept by self-updating apps (Squirrel: GitKraken, MongoDB Compass, Discord, ...)
	for _, app := range subdirs(L) {
		base := j(L, app.Name())
		if !exists(j(base, "Update.exe")) {
			continue
		}
		var vers []string
		for _, e := range subdirs(base) {
			if strings.HasPrefix(e.Name(), "app-") {
				vers = append(vers, e.Name())
			}
		}
		older, current := olderVersions(vers, func(n string) string { return n[4:] })
		if len(older) == 0 {
			continue
		}
		var old []string
		for _, v := range older {
			old = append(old, j(base, v))
		}
		add(Target{ID: "old-" + app.Name(), Cat: "Old app versions", Name: titleCase(app.Name()) + " old versions", Paths: old, Whole: true, Procs: []string{strings.ToLower(app.Name())}, Risk: "safe",
			Note: "Keeps the current version (" + current[4:] + "). Older copies are only used for rollback."})
	}
	return list
}
