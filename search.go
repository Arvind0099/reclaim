package main

// Search: finds files and folders anywhere on a drive by name, size, age and
// type, in parallel. Matched folders (e.g. node_modules) are not entered;
// their sizes are measured afterwards.

import (
	"errors"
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
	Online    float64 `json:"online,omitempty"` // size of a file that is only in the cloud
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
				return nil, errors.New("invalid regular expression: " + strings.ReplaceAll(err.Error(), "(?i)", ""))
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
	ID       int
	starting sync.Mutex // one Start at a time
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
	found    atomic.Int64 // bytes of every match, also of those not kept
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
	for _, x := range r.Roots { // someone who picks a Windows folder wants to see inside it
		r.IncludeSystem = r.IncludeSystem || skipDir(x)
	}
	s.starting.Lock()
	defer s.starting.Unlock()
	s.Cancel() // stop a previous search first
	s.mu.Lock()
	s.Req, s.Status, s.Err, s.hits, s.count, s.bytes, s.Ms, s.ToSize = r, "searching", "", nil, 0, 0, 0, 0
	s.Dirs.Store(0)
	s.Files.Store(0)
	s.Matches.Store(0)
	s.Sized.Store(0)
	s.found.Store(0)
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
	// A matched folder is reported as a whole and not searched inside. Without a
	// name to match, "files & folders" would stop at the first level, so it lists files.
	named := strings.TrimSpace(r.Query) != "" || len(r.Names) > 0
	wantDirs := r.Kind == "folders" || r.Kind == "any" && named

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
		s.found.Add(int64(h.Size))
	}

	isRoot := map[string]bool{}
	for _, x := range r.Roots {
		isRoot[strings.ToLower(x)] = true
	}
	visit := func(dir string, ents []Entry) bool {
		s.Dirs.Add(1)
		if r.Kind == "empty" && ents != nil && len(ents) == 0 && !isRoot[strings.ToLower(dir)] {
			h := SearchHit{Path: dir, Name: filepath.Base(dir), Dir: true, Cat: "Folder"}
			if fi, err := os.Stat(dir); err == nil {
				h.mod = fi.ModTime()
			}
			if ageOK(h.mod) && m.name(h.Name) {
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
				add(SearchHit{Path: filepath.Join(dir, e.name), Name: e.name, Size: float64(e.Size), Online: float64(e.Online), Cat: fileCat(e.name), mod: e.Mod})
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
			walkWith(root, walkOpts{par: 32, stop: &s.cancel}, visit)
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
				dirHits[i].Size = float64(sizeWith(dirHits[i].Path, 0, "", walkOpts{par: walkPar, stop: &s.cancel}))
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
	if len(hits) > searchKeep {
		hits = hits[:searchKeep]
	}
	for i := range hits {
		hits[i].Modified = hits[i].mod.Format(time.RFC3339)
		hits[i].Protected = quickReason(hits[i].Path) // deletes re-check with protectedReason
	}
	s.mu.Lock()
	s.hits, s.count, s.bytes = hits, s.Matches.Load(), float64(s.found.Load())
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
	o := map[string]any{"id": s.ID, "bytes": float64(s.found.Load()), "status": s.Status, "error": s.Err, "req": s.Req, "dirs": s.Dirs.Load(), "files": s.Files.Load(),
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

// Remove takes deleted items out of the results. paths is the set of deleted
// paths, in lower case.
func (s *Search) vanished(dir string, left map[string]bool) map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	gone := map[string]bool{}
	for _, h := range s.hits {
		if inside(h.Path, dir) && (h.Dir && !exists(h.Path) || !h.Dir && !left[strings.ToLower(h.Path)]) {
			gone[strings.ToLower(h.Path)] = true
		}
	}
	return gone
}

func (s *Search) Remove(paths map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keep []SearchHit // a new slice: the old one may be in use by a response
	for _, h := range s.hits {
		gone := false
		for p := strings.ToLower(h.Path); !gone; {
			gone = paths[p]
			up := filepath.Dir(p)
			if up == p {
				break
			}
			p = up
		}
		if !gone {
			keep = append(keep, h)
			continue
		}
		s.count--
		s.bytes -= h.Size
	}
	s.hits = keep
}

// Searches runs any number of searches side by side.
type Searches struct {
	mu   sync.Mutex
	list []*Search // oldest first
	seq  int
}

const keepSearches = 8 // finished searches kept open

// Start runs a new search, or repeats an open one when id is set.
func (x *Searches) Start(id int, r SearchReq) (*Search, error) {
	s := x.Get(id)
	if id == 0 || s == nil {
		s = &Search{Status: "idle"}
	}
	if err := s.Start(r); err != nil {
		return nil, err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if s.ID == 0 {
		x.seq++
		s.mu.Lock()
		s.ID = x.seq
		s.mu.Unlock()
		x.list = append(x.list, s)
	}
	for i := 0; len(x.list) > keepSearches && i < len(x.list)-1; {
		if x.list[i].busy() {
			i++
			continue
		}
		x.list = slices.Delete(x.list, i, i+1)
	}
	return s, nil
}

func (s *Search) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Status == "searching" || s.Status == "sizing"
}

// Get returns an open search; id 0 means the newest one. nil if there is none.
func (x *Searches) Get(id int) *Search {
	x.mu.Lock()
	defer x.mu.Unlock()
	for i := len(x.list) - 1; i >= 0; i-- {
		if id == 0 || x.list[i].ID == id {
			return x.list[i]
		}
	}
	return nil
}

func (x *Searches) All() []*Search {
	x.mu.Lock()
	defer x.mu.Unlock()
	return slices.Clone(x.list)
}

// Close stops a search and forgets its results.
func (x *Searches) Close(id int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.list = slices.DeleteFunc(x.list, func(s *Search) bool {
		if s.ID != id {
			return false
		}
		go s.Cancel()
		return true
	})
}
