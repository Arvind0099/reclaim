package main

// Audit log: one line per deleted item and per change made through Reclaim,
// kept on this PC in %LOCALAPPDATA%\Reclaim\audit.jsonl (JSON lines, so other
// tools can read it). The file rotates at 8 MB; one older file is kept.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"
)

type AuditEntry struct {
	Time   string `json:"time"`
	User   string `json:"user"`
	Admin  bool   `json:"admin,omitempty"`
	Source string `json:"source"` // app | cli | schedule | folders | search | map
	Action string `json:"action"` // clean | delete | recycle | startup | tool | schedule | protect
	Target string `json:"target"` // the path, or the name of the item
	Size   int64  `json:"size,omitempty"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

const (
	auditFile = "audit.jsonl"
	auditOld  = "audit.1.jsonl"
	auditMax  = 8 << 20
)

var auditMu sync.Mutex

// audit appends entries. Time and user are filled in here.
func audit(admin bool, entries ...AuditEntry) {
	if len(entries) == 0 {
		return
	}
	now, user := time.Now().Format(time.RFC3339), os.Getenv("USERNAME")
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	for _, e := range entries {
		e.Time, e.User, e.Admin = now, user, admin
		enc.Encode(e)
	}
	auditMu.Lock()
	defer auditMu.Unlock()
	os.MkdirAll(dataDir(), 0o755)
	p := dataFile(auditFile)
	if fi, err := os.Stat(p); err == nil && fi.Size() > auditMax {
		os.Rename(p, dataFile(auditOld))
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(b.Bytes())
}

// readAudit returns the newest entries first. q filters by text; limit <= 0
// returns everything.
func readAudit(limit int, q string) []AuditEntry {
	auditMu.Lock()
	defer auditMu.Unlock()
	q = strings.ToLower(strings.TrimSpace(q))
	var all []AuditEntry
	for _, name := range []string{auditOld, auditFile} {
		b, err := os.ReadFile(dataFile(name))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(bytes.NewReader(b))
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			line := sc.Bytes()
			var e AuditEntry
			if json.Unmarshal(line, &e) != nil {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(e.Target+" "+e.Action+" "+e.Source+" "+e.Error), q) {
				continue
			}
			all = append(all, e)
		}
	}
	out := []AuditEntry{}
	for i := len(all) - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
		out = append(out, all[i])
	}
	return out
}
