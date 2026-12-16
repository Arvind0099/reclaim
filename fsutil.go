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
	Born time.Time // created on this disk
	// Online is the full size of a cloud file that is not on this disk (its
	// Size is 0, because deleting it frees nothing here).
	Online int64
}

func (e Entry) Name() string { return e.name }
func (e Entry) IsDir() bool  { return e.dir }

// Touched is when the item last changed or appeared on this disk, whichever
// is later. Age limits use it: a file unzipped or downloaded today often
// carries a years-old "modified" date and must not count as old.
func (e Entry) Touched() time.Time {
	if e.Born.After(e.Mod) {
		return e.Born
	}
	return e.Mod
}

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

// limiter is a counting semaphore whose size can change while it is in use.
type limiter struct {
	mu   sync.Mutex
	cond *sync.Cond
	n    int
	max  int
}

func newLimiter(max int) *limiter {
	l := &limiter{max: max}
	l.cond = sync.NewCond(&l.mu)
	return l
}

func (l *limiter) acquire() {
	l.mu.Lock()
	for l.n >= l.max {
		l.cond.Wait()
	}
	l.n++
	l.mu.Unlock()
}

func (l *limiter) release() {
	l.mu.Lock()
	l.n--
	l.mu.Unlock()
	l.cond.Signal()
}

func (l *limiter) setMax(max int) {
	l.mu.Lock()
	l.max = max
	l.mu.Unlock()
	l.cond.Broadcast()
}

// Concurrency tuning (overridable via env for testing). listings is shared by
// every scan, so any number of scans can run at once without flooding the disk.
var (
	itemPar   = envInt("DC_ITEMS", 8)                // items measured at once
	walkPar   = envInt("DC_WALK", 8)                 // workers per folder walk
	listings  = newLimiter(envInt("DC_HANDLES", 32)) // folder listings at once, app-wide
	debugSlow = os.Getenv("DC_DEBUG") != ""
)

// scanSpeeds are the choices in Settings: how many folders are listed at once.
var scanSpeeds = map[string]int{"gentle": 4, "balanced": 32, "max": 64}

// setScanSpeed applies a speed from Settings (unknown values mean balanced).
func setScanSpeed(s string) {
	n, ok := scanSpeeds[s]
	if !ok {
		n = scanSpeeds["balanced"]
	}
	listings.setMax(envInt("DC_HANDLES", n))
}

// Reparse tags. A link points somewhere else and is never entered; cloud
// (OneDrive) items and compressed or deduplicated files are the real thing.
const (
	tagNameSurrogate = 0x20000000 // set on symlinks, junctions and mount points
	tagCloud         = 0x9000001A // IO_REPARSE_TAG_CLOUD_*, ignoring the variant bits
	tagAppExecLink   = 0x8000001B // app execution aliases in WindowsApps
)

func isLinkTag(dir bool, tag uint32) bool {
	if tag&tagNameSurrogate != 0 || tag == tagAppExecLink {
		return true
	}
	return dir && tag&0xFFFF0FFF != tagCloud
}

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
	listings.acquire()
	defer listings.release()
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
			link := a&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 && isLinkTag(dir, fd.Reserved0) // Reserved0 holds the tag
			size, online := int64(fd.FileSizeHigh)<<32|int64(fd.FileSizeLow), int64(0)
			// Online-only cloud files (OneDrive "Files On-Demand") use no local disk.
			const offline, recallOnOpen, recallOnAccess = 0x1000, 0x40000, 0x400000
			if a&(offline|recallOnOpen|recallOnAccess) != 0 {
				size, online = 0, size
			}
			out = append(out, Entry{
				name:   name,
				dir:    dir && !link,
				link:   link,
				Size:   size,
				Mod:    time.Unix(0, fd.LastWriteTime.Nanoseconds()),
				Born:   time.Unix(0, fd.CreationTime.Nanoseconds()),
				Online: online,
			})
		}
		if r, _, _ := procFindNextFileW.Call(h, uintptr(unsafe.Pointer(&fd))); r == 0 {
			break
		}
	}
	return out
}

// walkOpts tunes a walk. skip leaves out a folder and everything below it;
// stop ends the walk early.
type walkOpts struct {
	par  int
	skip func(path string) bool
	stop *atomic.Bool
}

// walk visits every directory under root using a fixed pool of `par` workers
// that share one queue. Each walk has its own pool, so a huge tree can't
// starve small ones. (Benchmarked: as fast as robocopy /MT.)
func walk(root string, par int, visit func(dir string, ents []Entry) bool) {
	walkWith(root, walkOpts{par: par}, visit)
}

func walkWith(root string, o walkOpts, visit func(dir string, ents []Entry) bool) {
	if o.skip != nil && o.skip(root) {
		return
	}
	q := make(chan string, 1<<16)
	var pending sync.WaitGroup
	push := func(d string) {
		select {
		case q <- d:
		default:
			go func() { q <- d }() // queue full: hand off without blocking the worker
		}
	}
	one := func(d string) {
		defer pending.Done()
		if o.stop != nil && o.stop.Load() {
			return
		}
		ents := readDir(d)
		if !visit(d, ents) {
			return
		}
		for _, e := range ents {
			if !e.dir {
				continue
			}
			p := filepath.Join(d, e.name)
			if o.skip != nil && o.skip(p) {
				continue
			}
			pending.Add(1)
			push(p)
		}
	}
	pending.Add(1)
	q <- root
	for i := 0; i < o.par; i++ {
		go func() {
			for d := range q {
				one(d)
			}
		}()
	}
	pending.Wait()
	close(q)
}

// sizeOf returns the bytes under path. olderThan>0 counts only files not
// touched within that duration; filter (glob) limits to top-level files.
func sizeOf(path string, olderThan time.Duration, filter string) int64 {
	return sizeWith(path, olderThan, filter, walkOpts{par: walkPar})
}

func sizeWith(path string, olderThan time.Duration, filter string, o walkOpts) int64 {
	fi, err := os.Lstat(path)
	if err != nil || o.skip != nil && o.skip(path) || isLink(path) {
		return 0
	}
	if !fi.IsDir() {
		return fi.Size()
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
	walkWith(path, o, func(dir string, ents []Entry) bool {
		var s int64
		for _, e := range ents {
			if e.dir || e.link || !cut.IsZero() && !e.Touched().Before(cut) {
				continue
			}
			if o.skip != nil && o.skip(filepath.Join(dir, e.name)) {
				continue
			}
			s += e.Size
		}
		total.Add(s)
		return true
	})
	return total.Load()
}

// isLink reports whether path itself is a junction, symlink or other link.
func isLink(path string) bool {
	p, err := syscall.UTF16PtrFromString(longPath(strings.TrimRight(path, `\`)))
	if err != nil {
		return false
	}
	a, err := syscall.GetFileAttributes(p)
	if err != nil || a&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return false
	}
	var fd win32FindData
	h, _, _ := procFindFirstFileExW.Call(uintptr(unsafe.Pointer(p)), 1, uintptr(unsafe.Pointer(&fd)), 0, 0, 0)
	if syscall.Handle(h) == syscall.InvalidHandle {
		return true // can't tell what it is: never follow it
	}
	procFindClose.Call(h)
	return isLinkTag(a&syscall.FILE_ATTRIBUTE_DIRECTORY != 0, fd.Reserved0)
}

var delSem = make(chan struct{}, 64) // limits concurrent delete calls

func removeFile(p string) bool {
	delSem <- struct{}{}
	defer func() { <-delSem }()
	lp := longPath(p)
	if os.Remove(lp) == nil {
		return true
	}
	os.Chmod(lp, 0o666) // clear read-only and retry
	return os.Remove(lp) == nil
}

// removeEmptyDir deletes a folder only if nothing is left in it.
func removeEmptyDir(p string) {
	lp := longPath(p)
	if os.Remove(lp) == nil {
		return
	}
	if ents := readDir(p); ents != nil && len(ents) == 0 { // empty but read-only
		os.Chmod(lp, 0o666)
		os.Remove(lp)
	}
}

// removeEmptyDirs deletes emptied folders, deepest level first. Folders of
// the same depth can't contain each other, so each level runs in parallel.
func removeEmptyDirs(dirs []string) {
	levels := map[int][]string{}
	deepest := 0
	for _, d := range dirs {
		n := strings.Count(d, `\`)
		levels[n] = append(levels[n], d)
		deepest = max(deepest, n)
	}
	for n := deepest; n >= 0; n-- {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 16)
		for _, d := range levels[n] {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				removeEmptyDir(d)
			}()
		}
		wg.Wait()
	}
}

// sweeper deletes trees in parallel. Files in use are skipped. Paths for which
// skip is true (folders the user protected) are left alone, with their parents.
type sweeper struct {
	skip func(path string) bool
	stop *atomic.Bool
	did  *swept // counts what was deleted; may be nil
}

type swept struct{ files, bytes atomic.Int64 }

func (s sweeper) file(p string, size int64) {
	if removeFile(p) && s.did != nil {
		s.did.files.Add(1)
		s.did.bytes.Add(size)
	}
}

func (s sweeper) skips(p string) bool { return s.skip != nil && s.skip(p) }

// tree deletes path completely.
func (s sweeper) tree(p string) {
	fi, err := os.Lstat(p)
	if err != nil || s.skips(p) {
		return
	}
	if !fi.IsDir() || isLink(p) {
		size := fi.Size()
		if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || fi.IsDir() {
			size = 0
		}
		s.file(p, size) // for a junction this removes only the link
		return
	}
	s.clear(p)
	removeEmptyDir(p)
}

// clear deletes everything inside dir but keeps dir itself: files are deleted
// by the walk's workers, then the emptied folders deepest-first.
func (s sweeper) clear(dir string) {
	var mu sync.Mutex
	var dirs []string
	walkWith(dir, walkOpts{par: 16, skip: s.skip, stop: s.stop}, func(d string, ents []Entry) bool {
		for _, e := range ents {
			if p := filepath.Join(d, e.name); !e.dir && !s.skips(p) {
				s.file(p, e.Size) // files and links (link only, never its target)
			}
		}
		if d != dir {
			mu.Lock()
			dirs = append(dirs, d)
			mu.Unlock()
		}
		return true
	})
	removeEmptyDirs(dirs)
}

// older deletes files not touched for `age`, on every level, and then the old
// folders that became empty. Each file is judged by its own date: the date of
// a folder says nothing about changes deeper inside it.
func (s sweeper) older(dir string, age time.Duration) {
	cut := time.Now().Add(-age)
	var mu sync.Mutex
	var dirs []string
	walkWith(dir, walkOpts{par: 16, skip: s.skip, stop: s.stop}, func(d string, ents []Entry) bool {
		for _, e := range ents {
			p := filepath.Join(d, e.name)
			switch {
			case e.link || !e.Touched().Before(cut) || s.skips(p):
			case e.dir:
				mu.Lock()
				dirs = append(dirs, p)
				mu.Unlock()
			default:
				s.file(p, e.Size)
			}
		}
		return true
	})
	removeEmptyDirs(dirs)
}

func removeTree(p string)                       { sweeper{}.tree(p) }
func clearDir(dir string)                       { sweeper{}.clear(dir) }
func removeOlder(dir string, age time.Duration) { sweeper{}.older(dir, age) }

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }
