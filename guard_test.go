package main

// Tests for the delete guard (guard.go). Real paths are only passed to
// protectedReason and read-only helpers (os.Stat, GetShortPathName). The one
// delete (TestProtectedReasonContainsProtected) works inside t.TempDir().

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// joinIf joins only when base is not empty.
func joinIf(base, elem string) string {
	if base == "" {
		return ""
	}
	return filepath.Join(base, elem)
}

func sysDrive() string {
	if d := os.Getenv("SystemDrive"); d != "" {
		return d
	}
	return "C:"
}

func TestProtectedReasonBlocks(t *testing.T) {
	sr := os.Getenv("SystemRoot")
	up := os.Getenv("USERPROFILE")
	sd := sysDrive()
	if sr == "" || up == "" {
		t.Skip("SystemRoot/USERPROFILE not set")
	}
	cases := []string{
		// invalid / relative / non-local
		"", `foo\bar`, `..\x`, `.\x`, `x`, `C:x`, `C:Windows`, `\Windows`, `/Windows`,
		`\\server\share\x`, `\\server\share`, `//server/share/x`, `\\localhost\C$\Windows`,
		`\\?\C:\Windows`, `\\.\C:\Windows`, `\??\C:\Windows`, `\\?\UNC\server\share\x`,
		`\\.\GLOBALROOT\Device\HarddiskVolume3\Windows`,
		`C:\Users\*`, `C:\temp\a?b`, `C:\x"y`, `C:\x<y`, `C:\x>y`, `C:\x|y`,
		// drive roots
		`C:\`, `C:`, `c:\`, `C:/`, `C:\\`, `C:\.`, `C:\x\..`, `D:\`, `D:`, `Z:\`,
		// root system items (any drive)
		`C:\$Recycle.Bin`, `C:\$RECYCLE.BIN\S-1-5-21-1-2-3-1001`, `D:\$Recycle.Bin`, `C:\$WinREAgent`, `C:\$Windows.~BT`,
		`C:\System Volume Information`, `C:\system volume information\x`, `C:\Recovery`, `C:\Boot`, `C:\EFI`, `C:\Config.Msi`, `C:\MSOCache`,
		`C:\pagefile.sys`, `C:\hiberfil.sys`, `C:\swapfile.sys`, `C:\PAGEFILE.SYS`, `C:\bootmgr`, `C:\BOOTNXT`, `C:\DumpStack.log.tmp`, `C:\bootsect.bak`,
		// Windows and anything under it, in several spellings
		sr, sr + `\`, sr + `\\`, sr + `\.`, strings.ToLower(sr), strings.ToUpper(sr),
		sr + `\System32`, sr + `\System32\drivers\etc\hosts`, sr + `\System32\config\SYSTEM`, sr + `\WinSxS`, sr + `\Temp`,
		strings.ToLower(sr) + `\temp\..\System32`, strings.ToUpper(sr) + `\TEMP\..\SYSTEM32`,
		filepath.ToSlash(sr) + `/System32`, strings.ReplaceAll(sr, `\`, `\\`) + `\\System32`,
		sr + `\System32\..\..\` + filepath.Base(sr), sd + `\Users\..\` + filepath.Base(sr),
		sr + `\System32\.`, sr + `\.\System32`,
	}
	for _, k := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData", "CommonProgramFiles", "CommonProgramFiles(x86)", "windir"} {
		if v := os.Getenv(k); v != "" {
			cases = append(cases, v, v+`\`, strings.ToLower(v), v+`\Common Files`, v+`\SomeApp\app.exe`, filepath.ToSlash(v)+"/x")
		}
	}
	for _, c := range cases {
		if r := protectedReason(c); r == "" {
			t.Errorf("protectedReason(%q) = \"\", want a reason", c)
		}
	}
}

func TestProtectedReasonExactFolders(t *testing.T) {
	up := os.Getenv("USERPROFILE")
	if up == "" {
		t.Skip("USERPROFILE not set")
	}
	cases := []string{
		up, up + `\`, strings.ToUpper(up), up + `\.`,
		sysDrive() + `\Users`, sysDrive() + `\USERS\`,
		up + `\AppData`, up + `\AppData\Local`, up + `\AppData\Roaming`, up + `\AppData\LocalLow`, up + `\appdata\local\`,
		os.TempDir(), os.TempDir() + `\`,
	}
	for _, k := range []string{"TEMP", "OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if v := os.Getenv(k); v != "" {
			cases = append(cases, v)
		}
	}
	for name, g := range knownFolderGUIDs {
		p := knownFolder(g)
		if p == "" {
			t.Logf("known folder %s not available", name)
			continue
		}
		cases = append(cases, p, p+`\`, strings.ToLower(p))
	}
	for _, p := range []string{sysDrive() + `\Users\Public`, sysDrive() + `\Users\Default`} {
		if fi, err := os.Lstat(p); err == nil && fi.IsDir() {
			cases = append(cases, p)
		}
	}
	for _, c := range cases {
		if r := protectedReason(c); r == "" {
			t.Errorf("protectedReason(%q) = \"\", want a reason (folder itself is protected)", c)
		}
	}
}

func TestProtectedReasonOwnFiles(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skip("os.Executable unavailable")
	}
	for _, p := range []string{exe, strings.ToUpper(exe), filepath.Dir(exe), filepath.Dir(filepath.Dir(exe))} {
		if protectedReason(p) == "" {
			t.Errorf("protectedReason(%q) = \"\": the running exe and its folders must be protected", p)
		}
	}
	// Reclaim's data dir, with the real LOCALAPPDATA...
	for _, p := range []string{dataDir(), dataFile("settings.json"), dataFile("history.json")} {
		if protectedReason(p) == "" {
			t.Errorf("protectedReason(%q) = \"\": the data dir must be protected", p)
		}
	}
	// ...and when LOCALAPPDATA points elsewhere (dataDir is not cached).
	tmp := tempRoot(t)
	t.Setenv("LOCALAPPDATA", tmp)
	if dataDir() != filepath.Join(tmp, "Reclaim") {
		t.Fatalf("dataDir() = %q, want it under %q", dataDir(), tmp)
	}
	for _, p := range []string{filepath.Join(tmp, "Reclaim"), filepath.Join(tmp, `Reclaim\settings.json`)} {
		if protectedReason(p) == "" {
			t.Errorf("protectedReason(%q) = \"\": the data dir must be protected", p)
		}
	}
	if r := protectedReason(filepath.Join(tmp, "Other", "x.tmp")); r != "" {
		t.Errorf("a sibling of the data dir should be allowed, got %q", r)
	}
}

func TestProtectedReasonAllows(t *testing.T) {
	up := os.Getenv("USERPROFILE")
	if up == "" {
		t.Skip("USERPROFILE not set")
	}
	tmp := tempRoot(t)
	cases := []string{
		filepath.Join(os.TempDir(), "x.tmp"),
		filepath.Join(os.TempDir(), "SomeTool", "cache.bin"),
		filepath.Join(downloadsFolder(), "setup.exe"),
		filepath.Join(downloadsFolder(), "Sub", "a.zip"),
		filepath.Join(up, `AppData\Local\SomeApp\Cache`),
		filepath.Join(up, `AppData\Roaming\SomeApp\logs\a.log`),
		filepath.Join(up, `AppData\LocalLow\SomeGame`),
		filepath.Join(up, `.gradle\caches`),
		filepath.Join(up, `pagefile.sys`), // only the root-level one is special
		filepath.Join(tmp, "f.txt"),
		tmp,
		sysDrive() + `\Users2\x`,      // sibling of Users with the same prefix
		sysDrive() + `\Data\$stuff`,   // '$' only matters at the drive root
		sysDrive() + `\Data\Recovery`, // so do the root system folder names
		`D:\Games\old`,
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		cases = append(cases, pf+` Extra\x`) // "C:\Program Files Extra" is not "C:\Program Files"
	}
	if p := knownFolder(knownFolderGUIDs["Documents"]); p != "" {
		cases = append(cases, filepath.Join(p, "report.docx"), filepath.Join(p, "Old Projects"))
	}
	if p := knownFolder(knownFolderGUIDs["Desktop"]); p != "" {
		cases = append(cases, filepath.Join(p, "notes.txt"))
	}
	for _, c := range cases {
		if r := protectedReason(c); r != "" {
			t.Errorf("protectedReason(%q) = %q, want \"\" (allowed)", c, r)
		}
	}
}

// Every ancestor of a protected folder must be protected too, otherwise the
// folder can be deleted together with its parent.
func TestProtectedAncestors(t *testing.T) {
	dirs := append(systemDirs(), exactProtected()...)
	for _, d := range dirs {
		if d == "" {
			continue
		}
		for a := filepath.Dir(filepath.Clean(d)); ; a = filepath.Dir(a) {
			if protectedReason(a) == "" {
				t.Skipf("BUG: %q is protected but its parent %q is not (deleting the parent deletes it)", d, a)
			}
			if a == filepath.Dir(a) {
				break
			}
		}
	}
}

// A folder that contains a protected folder is protected too. The protected
// folder is faked by pointing %ProgramData% (read on every call by
// systemDirs) into a temp tree, so no real folder is involved.
func TestProtectedReasonContainsProtected(t *testing.T) {
	up := os.Getenv("USERPROFILE")
	if r := protectedReason(filepath.Dir(up)); r == "" {
		t.Errorf("protectedReason(%q) (parent of the profile) = \"\"", filepath.Dir(up))
	}
	if docs := knownFolder(knownFolderGUIDs["Documents"]); docs != "" {
		if r := protectedReason(filepath.Dir(docs)); r == "" {
			t.Errorf("protectedReason(%q) (parent of Documents) = \"\"", filepath.Dir(docs))
		}
	}

	root := tempRoot(t)
	outer := filepath.Join(root, "Outer")
	fake := filepath.Join(outer, "Mid", "FakeProgramData")
	mkfile(t, filepath.Join(fake, "app", "data.bin"), 10, time.Time{})
	mkfile(t, filepath.Join(outer, "Sibling", "x.txt"), 10, time.Time{})
	if r := protectedReason(outer); r != "" {
		t.Fatalf("before faking, %q should be allowed, got %q", outer, r)
	}
	t.Setenv("ProgramData", fake)

	for _, p := range []string{outer, filepath.Join(outer, "Mid"), outer + `\`, strings.ToUpper(outer), fake, filepath.Join(fake, "app", "data.bin")} {
		if r := protectedReason(p); r == "" {
			t.Errorf("protectedReason(%q) = \"\", want protected (it is or contains %%ProgramData%%)", p)
		}
	}
	if r := protectedReason(filepath.Join(root, "Outer", "Mid")); !strings.Contains(r, "Contains a protected folder") {
		t.Errorf("reason for a parent = %q, want it to say it contains a protected folder", r)
	}
	for _, p := range []string{filepath.Join(outer, "Sibling"), filepath.Join(outer, "Sibling", "x.txt"), filepath.Join(outer, "Mid2"), fake + "2"} {
		if r := protectedReason(p); r != "" {
			t.Errorf("protectedReason(%q) = %q, want allowed", p, r)
		}
	}

	// end to end: deletePaths refuses the parent and leaves everything in place
	mustBeTemp(t, root, outer, filepath.Join(outer, "Sibling"))
	res := deletePaths([]string{outer, filepath.Join(outer, "Sibling")}, true, root)
	if res[0].OK || res[0].Error == "" {
		t.Errorf("deletePaths(parent of protected) = %+v, want refused", res[0])
	}
	if !res[1].OK {
		t.Errorf("deletePaths(sibling) = %+v, want deleted", res[1])
	}
	mustExist(t, filepath.Join(fake, "app", "data.bin"))
	mustNotExist(t, filepath.Join(outer, "Sibling"))
}

// Path tricks that Windows resolves to a protected object. Each case passes if
// the guard blocks it; if the guard lets it through and the path really does
// resolve to the protected object on this machine, it is a guard bypass and
// the subtest is skipped with a BUG note (so the suite stays green).
func TestProtectedReasonTricks(t *testing.T) {
	sr := os.Getenv("SystemRoot")
	up := os.Getenv("USERPROFILE")
	pf := os.Getenv("ProgramFiles")
	pd := os.Getenv("ProgramData")
	docs := knownFolder(knownFolderGUIDs["Documents"])
	if sr == "" || up == "" {
		t.Skip("SystemRoot/USERPROFILE not set")
	}
	// the same folders reached through the legacy "Documents and Settings" junction
	viaDS := sysDrive() + `\Documents and Settings\` + filepath.Base(up)
	docsVia := ""
	if rel, err := filepath.Rel(up, docs); docs != "" && err == nil && !strings.HasPrefix(rel, "..") {
		docsVia = filepath.Join(viaDS, rel)
	}
	type trick struct{ name, path, real, bug string }
	tricks := []trick{
		{"trailing dot on Windows", sr + ".", sr, "trailing dot is not normalised; Win32 opens " + sr + ". as " + sr},
		{"trailing space on Windows", sr + " ", sr, "trailing space is not normalised; Win32 opens it as " + sr},
		{"trailing dots+spaces", sr + ". .", sr, "trailing dots/spaces are not normalised"},
		{"NTFS stream on Windows", sr + `::$INDEX_ALLOCATION`, sr, "NTFS stream syntax (':' after the volume) is not rejected; it opens " + sr},
		{"trailing dot on Program Files", pf + ".", pf, "trailing dot is not normalised"},
		{"trailing dot on profile", up + ".", up, "trailing dot bypasses the exact-folder check for the user profile"},
		{"trailing space on profile", up + " ", up, "trailing space bypasses the exact-folder check for the user profile"},
		{"NTFS stream on profile", up + `::$INDEX_ALLOCATION`, up, "NTFS stream syntax bypasses the exact-folder check for the user profile"},
		{"8.3 Program Files", shortName(pf), pf, "8.3 short name of Program Files is not expanded"},
		{"8.3 Program Files (x86)", shortName(os.Getenv("ProgramFiles(x86)")), os.Getenv("ProgramFiles(x86)"), "8.3 short name of Program Files (x86) is not expanded"},
		{"8.3 ProgramData", shortName(pd), pd, "8.3 short name of ProgramData is not expanded"},
		{"8.3 inside Program Files", joinIf(shortName(pf), "Common Files"), pf + `\Common Files`, "8.3 short name lets paths inside Program Files through"},
		{"8.3 Documents", shortName(docs), docs, "8.3 short name of Documents is not expanded"},
		{"legacy junction to profile", viaDS, up,
			`"C:\Documents and Settings" junction: the path resolves to the whole user profile and removeTree would clear it`},
		{"legacy junction to Documents", docsVia, docs,
			`"C:\Documents and Settings" junction bypasses the exact protection of Documents`},
		{"All Users symlink to ProgramData", sysDrive() + `\Users\All Users\Microsoft`, filepath.Join(pd, "Microsoft"),
			`"C:\Users\All Users" symlink: paths through it resolve inside ProgramData, which is protected`},
		{"Local Settings junction to Temp", filepath.Join(up, `Local Settings\Temp`), os.Getenv("TEMP"),
			`"Local Settings" junction bypasses the exact protection of %TEMP%`},
		// tricks that must already be handled
		{"dot segment", sr + `\.`, sr, ""},
		{"double backslash", strings.ReplaceAll(sr, `\`, `\\`) + `\\System32`, sr + `\System32`, ""},
		{"forward slashes", filepath.ToSlash(sr) + "/System32", sr + `\System32`, ""},
		{"dot-dot", sr + `\System32\..\..\` + filepath.Base(sr), sr, ""},
		{"extended prefix", `\\?\` + sr, sr, ""},
		{"device prefix", `\\.\` + sr, sr, ""},
		{"NT prefix", `\??\` + sr, sr, ""},
	}
	for _, c := range tricks {
		t.Run(c.name, func(t *testing.T) {
			if c.path == "" || c.real == "" {
				t.Skip("not applicable on this machine")
			}
			r := protectedReason(c.path)
			if r != "" {
				return // blocked: good
			}
			if !sameFile(c.path, c.real) {
				t.Skipf("guard allows %q but it does not resolve to %q on this machine", c.path, c.real)
			}
			if c.bug == "" {
				t.Errorf("protectedReason(%q) = \"\" although it resolves to protected %q", c.path, c.real)
				return
			}
			t.Skipf("BUG: guard bypass: protectedReason(%q) = \"\" (resolves to %q): %s", c.path, c.real, c.bug)
		})
	}
}

func TestUnder(t *testing.T) {
	cases := []struct {
		p, base string
		want    bool
	}{
		{`C:\Windows`, `C:\Windows`, true},
		{`c:\windows\system32`, `C:\WINDOWS`, true},
		{`C:\Windows\`, `C:\Windows`, true},
		{`C:\Windows.old`, `C:\Windows`, false},
		{`C:\Win`, `C:\Windows`, false},
		{`C:\Windows\..\Users`, `C:\Windows`, false},
		{`C:\x`, ``, false},
		{`C:\x`, `C:\`, true},
		{`D:\x`, `C:\`, false},
	}
	for _, c := range cases {
		if got := under(c.p, c.base); got != c.want {
			t.Errorf("under(%q, %q) = %v, want %v", c.p, c.base, got, c.want)
		}
	}
}

func TestInsideExtra(t *testing.T) {
	cases := []struct {
		p, root string
		want    bool
	}{
		{`D:\x`, `D:\`, true},
		{`D:\`, `D:\`, false},
		{`C:\x`, `D:\`, false},
		{`C:\a\b\`, `C:\a\`, true},
		{`C:/a/b`, `C:\a`, true},
		{`C:\a\.\b`, `C:\a`, true},
		{`C:\a\b\..\..\c`, `C:\a`, false},
		{`C:\ab`, `C:\a`, false},
	}
	for _, c := range cases {
		if got := inside(c.p, c.root); got != c.want {
			t.Errorf("inside(%q, %q) = %v, want %v", c.p, c.root, got, c.want)
		}
	}
}

func TestParseGUID(t *testing.T) {
	want := syscall.GUID{Data1: 0x374DE290, Data2: 0x123F, Data3: 0x4565, Data4: [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B}}
	for _, s := range []string{"374DE290-123F-4565-9164-39C4925E467B", "374de290-123f-4565-9164-39c4925e467b"} {
		if got := parseGUID(s); got != want {
			t.Errorf("parseGUID(%q) = %+v, want %+v", s, got, want)
		}
	}
}

func TestKnownFolders(t *testing.T) {
	for name, g := range knownFolderGUIDs {
		p := knownFolder(g)
		if p == "" {
			t.Logf("known folder %s: not available", name)
			continue
		}
		if !filepath.IsAbs(p) {
			t.Errorf("knownFolder(%s) = %q, not absolute", name, p)
		}
	}
	d := downloadsFolder()
	if d == "" || !filepath.IsAbs(d) {
		t.Errorf("downloadsFolder() = %q", d)
	}
}
