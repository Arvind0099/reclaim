package main

// Fast, parallel file-system helpers: listing, measuring and deleting folders.
// Folders are listed with FindFirstFileExW (basic info + large fetch), which
// returns size, date and attributes in one call and is much faster than
// opening every directory. Reparse points (junctions/symlinks) are never
// followed; deleting one removes only the link itself.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Entry is one item of a directory listing.
type Entry struct {
	name string
	dir  bool // real directory (not a link)
	link bool // junction / symlink / other reparse point
	Size int64
	Mod  time.Time
}

func (e Entry) Name() string { return e.name }
func (e Entry) IsDir() bool  { return e.dir }

// win32FindData with the correct field sizes (syscall.Win32finddata is 2 bytes short).
type win32FindData struct {
	FileAttributes    uint32
	CreationTime      syscall.Filetime
	LastAccessTime    syscall.Filetime
	LastWriteTime     syscall.Filetime
	FileSizeHigh      uint32
	FileSizeLow       uint32
	Reserved0         uint32
	Reserved1         uint32
	FileName          [260]uint16
	AlternateFileName [14]uint16
}

var (
	procFindFirstFileExW = kernel32.NewProc("FindFirstFileExW")
	procFindNextFileW    = kernel32.NewProc("FindNextFileW")
	procFindClose        = kernel32.NewProc("FindClose")
)

// longPath adds the \\?\ prefix so paths over 260 characters work.
func longPath(p string) string {
	if strings.HasPrefix(p, `\\`) {
		return p
	}
	return `\\?\` + p
}

// Concurrency tuning (benchmarked with -bench scan; overridable via env for testing).
var (
	itemPar   = envInt("DC_ITEMS", 8)                         // items measured at once
	walkPar   = envInt("DC_WALK", 8)                          // workers per folder walk
	handleSem = make(chan struct{}, envInt("DC_HANDLES", 32)) // listings at once, app-wide
	debugSlow = os.Getenv("DC_DEBUG") != ""
)

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(k)); err == nil && n > 0 {
		return n
	}
	return def
}

// readDir lists a directory (unsorted). It returns nil if it can't be read.
func readDir(dir string) []Entry {
	pattern, err := syscall.UTF16PtrFromString(longPath(strings.TrimRight(dir, `\`) + `\*`))
	if err != nil {
		return nil
	}
	handleSem <- struct{}{}
	defer func() { <-handleSem }()
	if debugSlow {
		t0 := time.Now()
		defer func() {
			if d := time.Since(t0); d > time.Second {
				fmt.Printf("slow listing %v: %s\n", d.Round(time.Millisecond), dir)
			}
		}()
	}
	var fd win32FindData
	const findExInfoBasic, largeFetch = 1, 2
	h, _, _ := procFindFirstFileExW.Call(uintptr(unsafe.Pointer(pattern)), findExInfoBasic, uintptr(unsafe.Pointer(&fd)), 0, 0, largeFetch)
	if syscall.Handle(h) == syscall.InvalidHandle {
		return nil
	}
	defer procFindClose.Call(h)
	out := make([]Entry, 0, 16)
	for {
		name := syscall.UTF16ToString(fd.FileName[:])
		if name != "." && name != ".." {
			a := fd.FileAttributes
			dir := a&syscall.FILE_ATTRIBUTE_DIRECTORY != 0
			// OneDrive/cloud folders are reparse points too, but they are real folders: walk them.
			const cloudTag = 0x9000001A // IO_REPARSE_TAG_CLOUD_* (Reserved0 holds the tag)
			link := a&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 && !(dir && fd.Reserved0&0xFFFF0FFF == cloudTag)
			size := int64(fd.FileSizeHigh)<<32 | int64(fd.FileSizeLow)
			// Online-only cloud files (OneDrive "Files On-Demand") use no local disk.
			const offline, recallOnOpen, recallOnAccess = 0x1000, 0x40000, 0x400000
			if a&(offline|recallOnOpen|recallOnAccess) != 0 {
				size = 0
			}
			out = append(out, Entry{
				name: name,
				dir:  dir && !link,
				link: link,
				Size: size,
				Mod:  time.Unix(0, fd.LastWriteTime.Nanoseconds()),
			})
		}
		if r, _, _ := procFindNextFileW.Call(h, uintptr(unsafe.Pointer(&fd))); r == 0 {
			break
		}
	}
	return out
}

// walk visits every directory under root using a fixed pool of `par` workers
// that share one queue. Each walk has its own pool, so a huge tree can't
// starve small ones. (Benchmarked: as fast as robocopy /MT.)
func walk(root string, par int, visit func(dir string, ents []Entry) bool) {
	q := make(chan string, 1<<16)
	var pending sync.WaitGroup
	push := func(d string) {
		select {
		case q <- d:
		default:
			go func() { q <- d }() // queue full: hand off without blocking the worker
		}
	}
	pending.Add(1)
	q <- root
	for i := 0; i < par; i++ {
		go func() {
			for d := range q {
				ents := readDir(d)
				if visit(d, ents) {
					for _, e := range ents {
						if e.dir {
							pending.Add(1)
							push(filepath.Join(d, e.name))
						}
					}
				}
				pending.Done()
			}
		}()
	}
	pending.Wait()
	close(q)
}

// sizeOf returns the bytes under path. olderThan>0 counts only files not
// modified within that duration; filter (glob) limits to top-level files.
func sizeOf(path string, olderThan time.Duration, filter string) int64 {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0
	}
	if !fi.IsDir() {
		if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return 0
		}
		return fi.Size()
	}
	if isLink(path) {
		return 0
	}
	var cut time.Time
	if olderThan > 0 {
		cut = time.Now().Add(-olderThan)
	}
	var total atomic.Int64
	if filter != "" {
		for _, e := range readDir(path) {
			if ok, _ := filepath.Match(filter, e.name); ok && !e.dir && !e.link {
				total.Add(e.Size)
			}
		}
		return total.Load()
	}
	walk(path, walkPar, func(_ string, ents []Entry) bool {
		var s int64
		for _, e := range ents {
			if !e.dir && !e.link && (cut.IsZero() || e.Mod.Before(cut)) {
				s += e.Size
			}
		}
		total.Add(s)
		return true
	})
	return total.Load()
}

// isLink reports whether path itself is a junction or symlink.
func isLink(path string) bool {
	p, err := syscall.UTF16PtrFromString(longPath(path))
	if err != nil {
		return false
	}
	a, err := syscall.GetFileAttributes(p)
	return err == nil && a&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

var delSem = make(chan struct{}, 64) // limits concurrent delete calls

func removeFile(p string) {
	delSem <- struct{}{}
	defer func() { <-delSem }()
	lp := longPath(p)
	if os.Remove(lp) != nil {
		os.Chmod(lp, 0o666) // clear read-only and retry
		os.Remove(lp)
	}
}

// removeTree deletes path completely, in parallel. Files in use are skipped.
func removeTree(p string) {
	fi, err := os.Lstat(p)
	if err != nil {
		return
	}
	if !fi.IsDir() || isLink(p) {
		removeFile(p) // for a junction this removes only the link
		return
	}
	clearDir(p)
	removeFile(p)
}

// clearDir deletes everything inside dir but keeps dir itself: files are
// deleted by the walk's workers, then the emptied folders deepest-first.
func clearDir(dir string) {
	var mu sync.Mutex
	var dirs []string
	walk(dir, 16, func(d string, ents []Entry) bool {
		for _, e := range ents {
			if !e.dir {
				removeFile(filepath.Join(d, e.name)) // files and links (link only, never its target)
			}
		}
		if d != dir {
			mu.Lock()
			dirs = append(dirs, d)
			mu.Unlock()
		}
		return true
	})
	sort.Slice(dirs, func(i, j int) bool { return strings.Count(dirs[i], `\`) > strings.Count(dirs[j], `\`) })
	for _, d := range dirs {
		removeFile(d)
	}
}

// removeOlder deletes items not modified for `age`. A recently touched folder
// is opened (up to depth levels) so old files inside it still get removed.
func removeOlder(dir string, age time.Duration, depth int) {
	cut := time.Now().Add(-age)
	var wg sync.WaitGroup
	for _, e := range readDir(dir) {
		c := filepath.Join(dir, e.name)
		switch {
		case e.link:
			continue
		case e.Mod.Before(cut):
			wg.Add(1)
			go func() { defer wg.Done(); removeTree(c) }()
		case e.dir && depth > 0:
			wg.Add(1)
			go func() { defer wg.Done(); removeOlder(c, age, depth-1) }()
		}
	}
	wg.Wait()
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }
