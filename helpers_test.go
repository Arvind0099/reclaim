package main

// Shared helpers for the tests. Everything that creates, changes or deletes
// files works only inside t.TempDir(); mustBeTemp is a seatbelt called before
// every delete-family call so a mistake in a test can never reach real files.

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// tempRoot returns a fresh t.TempDir() after checking it really lives in the
// system temp folder.
func tempRoot(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if !isWithin(d, os.TempDir()) {
		t.Fatalf("t.TempDir() %q is not inside %q", d, os.TempDir())
	}
	return d
}

// isWithin is an independent (test-only) "strictly inside" check that does not
// rely on the code under test.
func isWithin(p, root string) bool {
	p = strings.ToLower(filepath.Clean(p))
	root = strings.ToLower(strings.TrimRight(filepath.Clean(root), `\`)) + `\`
	return !strings.Contains(p, "..") && strings.HasPrefix(p, root) && len(p) > len(root)
}

// mustBeTemp stops the test before any delete call if a path is not strictly
// inside the given temp root.
func mustBeTemp(t *testing.T, root string, paths ...string) {
	t.Helper()
	if !isWithin(root, os.TempDir()) {
		t.Fatalf("SAFETY: root %q is not inside the temp folder", root)
	}
	for _, p := range paths {
		if !isWithin(p, root) {
			t.Fatalf("SAFETY: refusing to delete %q: not inside %q", p, root)
		}
	}
}

func daysAgo(n int) time.Time { return time.Now().AddDate(0, 0, -n) }

func setMod(t *testing.T, p string, mod time.Time) {
	t.Helper()
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
}

// mkfile writes a file of n bytes (creating parents) and sets its modification
// time when mod is not zero.
func mkfile(t *testing.T, p string, n int, mod time.Time) {
	t.Helper()
	writeBytes(t, p, bytes.Repeat([]byte{'x'}, n))
	if !mod.IsZero() {
		setMod(t, p, mod)
	}
}

func writeBytes(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

// randBytes returns n deterministic pseudo-random bytes.
func randBytes(seed int64, n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

func mustExist(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); err != nil {
		t.Errorf("%s should exist: %v", p, err)
	}
}

func mustNotExist(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); err == nil {
		t.Errorf("%s should have been deleted", p)
	}
}

// junction creates a directory junction link -> target (no admin rights
// needed). Both must be inside temp folders. Skips the test if it can't.
func junction(t *testing.T, link, target string) {
	t.Helper()
	if !isWithin(link, os.TempDir()) || !isWithin(target, os.TempDir()) {
		t.Fatalf("SAFETY: junction %q -> %q must be inside the temp folder", link, target)
	}
	out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Skipf("cannot create a junction here: %v %s", err, out)
	}
}

// sameFile reports whether a and b resolve to the same file system object
// (read-only: it only stats both paths).
func sameFile(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}
	fb, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(fa, fb)
}

// shortName returns the 8.3 short form of an existing path ("" if none).
func shortName(p string) string {
	u, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 1024)
	n, err := syscall.GetShortPathName(u, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return ""
	}
	s := syscall.UTF16ToString(buf[:n])
	if strings.EqualFold(s, p) {
		return ""
	}
	return s
}
