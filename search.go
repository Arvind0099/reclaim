package main

// Search: finds files and folders anywhere on a drive by name, size, age and
// type, in parallel. Matched folders (e.g. node_modules) are not entered;
// their sizes are measured afterwards.

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type SearchReq struct {
	Root          string   `json:"root"`
	Roots         []string `json:"roots"` // several drives or folders, searched together
	Query         string   `json:"query"`
	Mode          string   `json:"mode"` // contains | glob | regex
	Kind          string   `json:"kind"` // files | folders | any | empty
	Exts          []string `json:"exts"`
	Names         []string `json:"names"` // exact folder/file names (case-insensitive)
	MinSize       int64    `json:"minSize"`
	MaxSize       int64    `json:"maxSize"`
	OlderDays     int      `json:"olderDays"`
	NewerDays     int      `json:"newerDays"`
	IncludeSystem bool     `json:"includeSystem"`
}

type SearchHit struct {
	Path      string  `json:"path"`
	Name      string  `json:"name"`
	Dir       bool    `json:"dir"`
	Size      float64 `json:"size"`
	Modified  string  `json:"modified"`
	Cat       string  `json:"cat"`
	Protected string  `json:"protected,omitempty"`
	mod       time.Time
}

const searchKeep = 20000 // largest results kept

type matcher struct {
	terms []string
	globs []string
	re    *regexp.Regexp
	exts  map[string]bool
	names map[string]bool
}

func newMatcher(r SearchReq) (*matcher, error) {
	m := &matcher{exts: map[string]bool{}, names: map[string]bool{}}
	q := strings.TrimSpace(r.Query)
	switch r.Mode {
	case "regex":
		if q != "" {
			re, err := regexp.Compile("(?i)" + q)
			if err != nil {
				return nil, errors.New("invalid regular expression: " + err.Error())
			}
			m.re = re
		}
	case "glob":
		for _, g := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return r == ';' || r == ',' }) {
			g = strings.TrimSpace(g)
			if _, err := filepath.Match(g, ""); err != nil {
				return nil, errors.New("invalid pattern: " + g)
			}
			m.globs = append(m.globs, g)
		}
	default:
		m.terms = strings.Fields(strings.ToLower(q))
	}
	for _, e := range r.Exts {
		m.exts["."+strings.TrimPrefix(strings.ToLower(strings.TrimSpace(e)), ".")] = true
	}
	for _, n := range r.Names {
		m.names[strings.ToLower(n)] = true
	}
	return m, nil
}

// name reports whether a file/folder name matches the text part of the query.
func (m *matcher) name(n string) bool {
	l := strings.ToLower(n)
	if len(m.names) > 0 && !m.names[l] {
		return false
	}
	for _, t := range m.terms {
		if !strings.Contains(l, t) {
			return false
		}
	}
	if len(m.globs) > 0 {
		ok := false
		for _, g := range m.globs {
			if hit, _ := filepath.Match(g, l); hit {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if m.re != nil && !m.re.MatchString(n) {
		return false
	}
	return true
}

func (m *matcher) ext(n string) bool {
	return len(m.exts) == 0 || m.exts[strings.ToLower(filepath.Ext(n))]
}

type Search struct {
	mu       sync.Mutex
	Req      SearchReq
	Status   string // idle | searching | sizing | done | error
	Err      string
	Dirs     atomic.Int64
	Files    atomic.Int64
	Matches  atomic.Int64
	Sized    atomic.Int64
	ToSize   int64
	hits     []SearchHit
	count    int64
	bytes    float64
	started  time.Time
	Ms       int64
	cancel   atomic.Bool
	finished chan struct{}
}

// skipDir: system areas skipped unless "include Windows" is on (faster and
// nothing there may be deleted anyway).
func skipDir(p string) bool {
	if under(p, os.Getenv("SystemRoot")) {
		return true
	}
	vol := filepath.VolumeName(p)
	rest := strings.Trim(p[len(vol):], `\`)
	if !strings.Contains(rest, `\`) {
		l := strings.ToLower(rest)
		return strings.HasPrefix(l, "$") || l == "system volume information" || l == "recovery"
	}
	return false
}

func (s *Search) Start(r SearchReq) error {
	if len(r.Roots) == 0 {
		r.Roots = []string{r.Root}
	}
	var roots []string
	for _, x := range r.Roots {
		if !filepath.IsAbs(x) {
			return errors.New("choose a full folder path to search")
		}
		x = filepath.Clean(x) // readDir's \\?\ form doesn't normalise "/" or "."
		if fi, err := os.Stat(x); err != nil || !fi.IsDir() {
			return errors.New("folder not found: " + x)
		}
		roots = append(roots, x)
	}
	r.Roots = distinctRoots(roots) // a folder inside another root is searched once
	r.Root = r.Roots[0]
	m, err := newMatcher(r)
	if err != nil {
		return err
	}
	s.Cancel() // stop a previous search first
	s.mu.Lock()
	s.Req, s.Status, s.Err, s.hits, s.count, s.bytes, s.Ms, s.ToSize = r, "searching", "", nil, 0, 0, 0, 0
	s.Dirs.Store(0)
	s.Files.Store(0)
	s.Matches.Store(0)
	s.Sized.Store(0)
	s.cancel.Store(false)
	s.started = time.Now()
	s.finished = make(chan struct{})
	s.mu.Unlock()
	go s.run(r, m)
	return nil
}

func (s *Search) Cancel() {
	s.mu.Lock()
	ch := s.finished
	running := s.Status == "searching" || s.Status == "sizing"
	s.mu.Unlock()
	if running && ch != nil {
		s.cancel.Store(true)
		<-ch
	}
}

func (s *Search) run(r SearchReq, m *matcher) {
	defer close(s.finished)
	var older, newer time.Time
	if r.OlderDays > 0 {
		older = time.Now().AddDate(0, 0, -r.OlderDays)
	}
	if r.NewerDays > 0 {
		newer = time.Now().AddDate(0, 0, -r.NewerDays)
	}
	ageOK := func(t time.Time) bool {
		return (older.IsZero() || t.Before(older)) && (newer.IsZero() || t.After(newer))
	}
	sizeOK := func(n int64) bool { return n >= r.MinSize && (r.MaxSize <= 0 || n <= r.MaxSize) }
	wantFiles := r.Kind == "" || r.Kind == "files" || r.Kind == "any"
	wantDirs := r.Kind == "folders" || r.Kind == "any"

	var mu sync.Mutex
	var hits, dirHits []SearchHit
	add := func(h SearchHit) {
		mu.Lock()
		hits = append(hits, h)
		if len(hits) >= 2*searchKeep { // keep only the largest
			sort.Slice(hits, func(i, j int) bool { return hits[i].Size > hits[j].Size })
			hits = hits[:searchKeep]
		}
		mu.Unlock()
		s.Matches.Add(1)
	}

	isRoot := map[string]bool{}
	for _, x := range r.Roots {
		isRoot[strings.ToLower(x)] = true
	}
	visit := func(dir string, ents []Entry) bool {
		if s.cancel.Load() {
			for i := range ents {
				ents[i].dir = false // stop descending
			}
			return false
		}
		s.Dirs.Add(1)
		if r.Kind == "empty" && ents != nil && len(ents) == 0 && !isRoot[strings.ToLower(dir)] {
			h := SearchHit{Path: dir, Name: filepath.Base(dir), Dir: true, Cat: "Folder"}
			if fi, err := os.Stat(dir); err == nil {
				h.mod = fi.ModTime()
			}
			if ageOK(h.mod) {
				add(h)
			}
		}
		var nFiles int64
		for i := range ents {
			e := &ents[i]
			if e.link {
				continue
			}
			if e.dir {
				p := filepath.Join(dir, e.name)
				if !r.IncludeSystem && skipDir(p) {
					e.dir = false // don't enter it
					continue
				}
				if wantDirs && m.name(e.name) && ageOK(e.Mod) {
					mu.Lock()
					dirHits = append(dirHits, SearchHit{Path: p, Name: e.name, Dir: true, Cat: "Folder", mod: e.Mod})
					mu.Unlock()
					e.dir = false // measured later, not searched inside
				}
				continue
			}
			nFiles++
			if wantFiles && sizeOK(e.Size) && ageOK(e.Mod) && m.ext(e.name) && m.name(e.name) {
				add(SearchHit{Path: filepath.Join(dir, e.name), Name: e.name, Size: float64(e.Size), Cat: fileCat(e.name), mod: e.Mod})
			}
		}
		s.Files.Add(nFiles)
		return true
	}
	// Drives are searched at the same time: separate disks don't slow each other down.
	var walks sync.WaitGroup
	for _, root := range r.Roots {
		walks.Add(1)
		go func() {
			defer walks.Done()
			walk(root, 32, visit)
		}()
	}
	walks.Wait()

	// measure matched folders (4 at a time)
	if len(dirHits) > 0 && !s.cancel.Load() {
		s.mu.Lock()
		s.Status, s.ToSize = "sizing", int64(len(dirHits))
		s.mu.Unlock()
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for i := range dirHits {
			if s.cancel.Load() {
				break
			}
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				dirHits[i].Size = float64(sizeOf(dirHits[i].Path, 0, ""))
				<-sem
				s.Sized.Add(1)
			}()
		}
		wg.Wait()
		for _, h := range dirHits {
			if sizeOK(int64(h.Size)) {
				add(h)
			}
		}
	}

	sort.Slice(hits, func(i, j int) bool { return hits[i].Size > hits[j].Size })
	var total float64
	for _, h := range hits {
		total += h.Size
	}
	if len(hits) > searchKeep {
		hits = hits[:searchKeep]
	}
	for i := range hits {
		hits[i].Modified = hits[i].mod.Format(time.RFC3339)
		hits[i].Protected = quickReason(hits[i].Path) // deletes re-check with protectedReason
	}
	s.mu.Lock()
	s.hits, s.count, s.bytes = hits, s.Matches.Load(), total
	s.Ms = time.Since(s.started).Milliseconds()
	if s.cancel.Load() {
		s.Status = "cancelled"
	} else {
		s.Status = "done"
	}
	s.mu.Unlock()
}

func (s *Search) JSON(withResults bool, limit int) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := map[string]any{"status": s.Status, "error": s.Err, "req": s.Req, "dirs": s.Dirs.Load(), "files": s.Files.Load(),
		"matches": s.Matches.Load(), "sized": s.Sized.Load(), "toSize": s.ToSize, "ms": s.Ms}
	if s.Status == "searching" || s.Status == "sizing" {
		o["elapsed"] = time.Since(s.started).Milliseconds()
	}
	if withResults && (s.Status == "done" || s.Status == "cancelled") {
		h := s.hits
		if limit > 0 && len(h) > limit {
			h = h[:limit]
		}
		o["results"], o["count"], o["bytes"], o["kept"] = nonNil(h), s.count, s.bytes, len(s.hits)
	}
	return o
}
