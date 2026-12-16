package main

// Tests for cli.go and for pure helpers in tools.go and targets.go. Nothing
// here cleans or runs a tool: runCLI is only called with commands that read,
// and with wrong arguments.

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFmtSize(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{0, "0 B"},
		{1, "1 B"},
		{1023, "1023 B"},
		{1024, "1 KB"},
		{1536, "1 KB"},
		{1<<20 - 1, "1023 KB"},
		{1 << 20, "1 MB"},
		{5<<20 + 1, "5 MB"},
		{1<<30 - 1, "1023 MB"},
		{1 << 30, "1.00 GB"},
		{3 << 29, "1.50 GB"},
		{1 << 40, "1024.00 GB"},
		{-5, "-5 B"},
	}
	for _, c := range cases {
		if got := fmtSize(c.n); got != c.want {
			t.Errorf("fmtSize(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestHuman(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{0, "0 KB"},
		{1023, "0 KB"},
		{2048, "2 KB"},
		{1<<20 - 1, "1023 KB"},
		{1 << 20, "1 MB"},
		{700 << 20, "700 MB"},
		{1 << 30, "1.0 GB"},
		{3 << 29, "1.5 GB"},
		{13 << 30, "13.0 GB"},
	}
	for _, c := range cases {
		if got := human(c.n); got != c.want {
			t.Errorf("human(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestVersionKeyAndLess(t *testing.T) {
	keys := map[string][]int{
		"1.2.3":        {1, 2, 3},
		"10.0.1-b2":    {10, 0, 1, -1, 'b', 2},
		"2024.3.1.567": {2024, 3, 1, 567},
		"1.x.3":        {1, -1, 'x', 3},
		"v1.2":         nil,
		"":             nil,
		"abc":          nil,
	}
	for in, want := range keys {
		got := versionKey(in)
		if len(got) != len(want) {
			t.Errorf("versionKey(%q) = %v, want %v", in, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("versionKey(%q) = %v, want %v", in, got, want)
				break
			}
		}
	}
	less := []struct {
		a, b string
		want bool
	}{
		{"1.2", "1.10", true},
		{"1.10", "1.2", false},
		{"1.2.3", "1.2", false},
		{"1.2", "1.2.0", false}, // the same version
		{"1.2.0-beta", "1.2", true},
		{"1.2.3", "1.2.3", false},
		{"0.9.9", "1.0.0", true},
	}
	for _, c := range less {
		if got := versionLess(versionKey(c.a), versionKey(c.b)); got != c.want {
			t.Errorf("versionLess(%s, %s) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestTitleCase(t *testing.T) {
	for in, want := range map[string]string{"discord": "Discord", "Slack": "Slack", "": "", "a": "A", "gitKraken": "GitKraken"} {
		if got := titleCase(in); got != want {
			t.Errorf("titleCase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLockedBuf(t *testing.T) {
	var b lockedBuf
	b.Write([]byte("line1\r\nprogress 10%\rprogress 50%\rprogress 100%\r\ndone\n"))
	if got, want := b.String(), "line1\nprogress 100%\ndone"; got != want {
		t.Errorf("lockedBuf.String() = %q, want %q", got, want)
	}
	var big lockedBuf
	big.Write([]byte(strings.Repeat("a", 7000) + "END"))
	s := big.String()
	if !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "END") || len(s) != len("…")+6000 {
		t.Errorf("long output not trimmed to the last 6000 bytes: len %d", len(s))
	}
	var empty lockedBuf
	if empty.String() != "" {
		t.Error("empty buffer should print nothing")
	}
}

func TestErrString(t *testing.T) {
	var err error = errString("boom")
	if err.Error() != "boom" {
		t.Errorf("errString = %q", err.Error())
	}
}

// captureOutput runs f with stdout and stderr redirected and returns both.
func captureOutput(t *testing.T, f func()) (string, string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	ro, wo, _ := os.Pipe()
	re, we, _ := os.Pipe()
	os.Stdout, os.Stderr = wo, we
	outC, errC := make(chan string), make(chan string)
	go func() { b, _ := io.ReadAll(ro); outC <- string(b) }()
	go func() { b, _ := io.ReadAll(re); errC <- string(b) }()
	func() {
		defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
		f()
	}()
	wo.Close()
	we.Close()
	return <-outC, <-errC
}

func TestRunCLIPrintOnly(t *testing.T) {
	var code int
	out, _ := captureOutput(t, func() { code = runCLI([]string{"version"}) })
	if code != 0 || !strings.HasPrefix(out, "Reclaim ") {
		t.Errorf("version: code %d, output %q", code, out)
	}
	for _, h := range []string{"help", "/?"} {
		out, _ = captureOutput(t, func() { code = runCLI([]string{h}) })
		if code != 0 || !strings.Contains(out, "Usage:") || !strings.Contains(out, "clean --safe") {
			t.Errorf("%s: code %d, output %q", h, code, out)
		}
	}
	out, errOut := captureOutput(t, func() { code = runCLI([]string{"definitely-not-a-command"}) })
	if code != 2 || !strings.Contains(errOut, "unknown command") || out != "" {
		t.Errorf("unknown command: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"0": 0, "100": 100, "500KB": 500 << 10, "10 mb": 10 << 20, "1.5G": 3 << 29, "2TB": 2 << 40, "7b": 7} {
		if got, err := parseSize(in); err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v, want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "MB", "-5", "ten", "NaN", "inf", "9e99", "5 parsecs"} {
		if got, err := parseSize(bad); err == nil {
			t.Errorf("parseSize(%q) = %d, want an error", bad, got)
		}
	}
}

func TestReadOnlyCommands(t *testing.T) {
	useTempData(t)
	root := tempRoot(t)
	b := randBytes(1, 3000)
	writeBytes(t, filepath.Join(root, "a.bin"), b)
	writeBytes(t, filepath.Join(root, `sub\b.bin`), b)
	run := func(args ...string) map[string]any {
		t.Helper()
		code := 0
		out, errOut := captureOutput(t, func() { code = runCLI(args) })
		var v map[string]any
		if err := json.Unmarshal([]byte(out), &v); err != nil || code != 0 {
			t.Fatalf("%v: code %d, %v, %q %q", args, code, err, out, errOut)
		}
		return v
	}
	first := func(v map[string]any, k string) map[string]any { return v[k].([]any)[0].(map[string]any) }
	if f := first(run("analyze", root, "--json"), "folders"); f["size"] != 6000.0 || f["files"] != 2.0 { // flag after the folder
		t.Errorf("analyze = %v", f)
	}
	if f := first(run("dups", "--min", "1KB", root, "--json"), "folders"); f["wasted"] != 3000.0 {
		t.Errorf("dups = %v", f)
	}
	if f := run("search", "--in", root, "b.bin", "--json"); f["count"] != 1.0 {
		t.Errorf("search = %v", f)
	}
	if f := run("search", "*.bin", "--in", root, "--json"); f["count"] != 2.0 {
		t.Errorf("search with a pattern = %v", f)
	}
	if len(run("drives", "--json")["drives"].([]any)) == 0 {
		t.Error("no drives")
	}
	run("history", "--json")
	run("audit", "--json")
	for _, bad := range [][]string{{"analyze"}, {"analyze", filepath.Join(root, "missing")}, {"dups", root, "--min", "x"}, {"search", "x", "--in", root, "--kind", "ghosts"}, {"clean"}, {"clean", "--safe", "extra"}} {
		code := 0
		out, errOut := captureOutput(t, func() { code = runCLI(bad) })
		if code != 2 || errOut == "" || out != "" {
			t.Errorf("%v: code %d, %q %q", bad, code, out, errOut)
		}
	}
}

// A mistyped id used to look like a successful cleanup.
func TestCleanUnknownID(t *testing.T) {
	fakeProfile(t)
	code := 0
	_, errOut := captureOutput(t, func() { code = runCLI([]string{"clean", "--ids", "no-such-item", "--yes"}) })
	if code != 2 || !strings.Contains(errOut, "no-such-item") {
		t.Errorf("code %d, %q", code, errOut)
	}
}
