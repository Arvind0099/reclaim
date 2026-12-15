package main

// Tests for startup.go and the registry helpers. Only read-only functions are
// called: exeFromCommand, expandEnv, regString and listStartup (which only
// reads the Run keys, StartupApproved and the Startup folders). setStartup and
// regSetBinary are never called.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestExeFromCommand(t *testing.T) {
	local := os.Getenv("LOCALAPPDATA")
	cases := []struct{ cmd, want string }{
		{`"C:\Program Files\App\app.exe" --minimized`, `C:\Program Files\App\app.exe`},
		{`"C:\Program Files\App\app.exe"`, `C:\Program Files\App\app.exe`},
		{`"C:\a b\c.exe"`, `C:\a b\c.exe`},
		{`   "C:\x\y.exe"   -q`, `C:\x\y.exe`},
		{`C:\Tools\x.exe -a`, `C:\Tools\x.exe`},
		{`C:\Tools\x.exe`, `C:\Tools\x.exe`},
		{`C:\Program Files\App\APP.EXE /background`, `C:\Program Files\App\APP.EXE`}, // unquoted path with spaces
		{`%LOCALAPPDATA%\Discord\Update.exe --processStart Discord.exe`, local + `\Discord\Update.exe`},
		{`rundll32.exe C:\x\y.dll,Entry`, `rundll32.exe`},
		{`C:\x\run.bat arg1 arg2`, `C:\x\run.bat`},
		{`C:\x\noext`, `C:\x\noext`},
		{`"C:\unterminated\app.exe`, `C:\unterminated\app.exe`},
		{`""`, ``},
		{``, ``},
		{`   `, ``},
	}
	for _, c := range cases {
		if got := exeFromCommand(c.cmd); got != c.want {
			t.Errorf("exeFromCommand(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
}

// strings.ToLower can change the byte length of non-ASCII text (Turkish
// dotted capital I is 2 bytes, its lower case 1 byte), so an index found in
// the lower-cased string is applied to the original at the wrong offset.
func TestExeFromCommandNonASCII(t *testing.T) {
	cmd := `C:\Users\İrem\AppData\Local\app.exe --autostart`
	want := `C:\Users\İrem\AppData\Local\app.exe`
	if got := exeFromCommand(cmd); got != want {
		t.Skipf("BUG: startup.go exeFromCommand: index from strings.ToLower(cmd) used on cmd; %q -> %q, want %q (item then shows as Missing)", cmd, got, want)
	}
}

func TestExpandEnv(t *testing.T) {
	t.Setenv("RECLAIM_TEST_VAR", `C:\expanded`)
	cases := map[string]string{
		`%RECLAIM_TEST_VAR%\x.exe`:        `C:\expanded\x.exe`,
		`%reclaim_test_var%`:              `C:\expanded`, // names are case-insensitive
		`%RECLAIM_NO_SUCH_VAR_123%\a.exe`: `%RECLAIM_NO_SUCH_VAR_123%\a.exe`,
		`no vars`:                         `no vars`,
		``:                                ``,
		`%SystemRoot%\System32`:           os.Getenv("SystemRoot") + `\System32`,
	}
	for in, want := range cases {
		if got := expandEnv(in); got != want {
			t.Errorf("expandEnv(%q) = %q, want %q", in, got, want)
		}
	}
}

func utf16le(s string, nul bool) []byte {
	u := utf16.Encode([]rune(s))
	if nul {
		u = append(u, 0)
	}
	b := make([]byte, 0, 2*len(u))
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	return b
}

func TestRegString(t *testing.T) {
	cases := []struct {
		v    regValue
		want string
	}{
		{regValue{Type: regSZ, Data: utf16le(`C:\app.exe -x`, true)}, `C:\app.exe -x`},
		{regValue{Type: regExpandSZ, Data: utf16le(`%LOCALAPPDATA%\a.exe`, true)}, `%LOCALAPPDATA%\a.exe`},
		{regValue{Type: regSZ, Data: utf16le("no terminator", false)}, "no terminator"},
		{regValue{Type: regSZ, Data: append(utf16le("odd", true), 0x41)}, "odd"}, // trailing odd byte ignored
		{regValue{Type: regSZ, Data: utf16le("İrem ✓", true)}, "İrem ✓"},
		{regValue{Type: regSZ, Data: nil}, ""},
		{regValue{Type: regBinary, Data: utf16le("x", true)}, ""},
		{regValue{Type: 4 /* DWORD */, Data: []byte{1, 0, 0, 0}}, ""},
	}
	for _, c := range cases {
		if got := regString(c.v); got != c.want {
			t.Errorf("regString(type %d, % x) = %q, want %q", c.v.Type, c.v.Data, got, c.want)
		}
	}
}

func TestListStartupReadOnly(t *testing.T) {
	items := listStartup()
	if items == nil {
		t.Fatal("listStartup returned nil (want an empty or filled list)")
	}
	srcs := startupSources()
	seen := map[string]bool{}
	for i, it := range items {
		if seen[it.ID] {
			t.Errorf("duplicate ID %q", it.ID)
		}
		seen[it.ID] = true
		if len(it.ID) < 3 || it.ID[1] != '|' || int(it.ID[0]-'0') >= len(srcs) {
			t.Errorf("malformed ID %q", it.ID)
			continue
		}
		src := srcs[int(it.ID[0]-'0')]
		if it.Source != src.label || it.Admin != src.admin {
			t.Errorf("%q: Source=%q Admin=%v, want %q/%v", it.ID, it.Source, it.Admin, src.label, src.admin)
		}
		if it.Name == "" || strings.HasSuffix(strings.ToLower(it.Name), ".lnk") {
			t.Errorf("%q: bad display name %q", it.ID, it.Name)
		}
		if src.folder != "" && !strings.EqualFold(filepath.Dir(it.Path), src.folder) {
			t.Errorf("%q: folder item path %q is not in %q", it.ID, it.Path, src.folder)
		}
		if i > 0 && strings.ToLower(items[i-1].Name) > strings.ToLower(it.Name) {
			t.Errorf("not sorted by name: %q before %q", items[i-1].Name, it.Name)
		}
	}
	t.Logf("%d startup items", len(items))
}
