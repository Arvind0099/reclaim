package main

// The safety guard. Every delete that comes from a user-chosen path (search
// results, folder analyzer, custom cleanup folders) must pass protectedReason.
// Windows, program folders, drive roots, boot files and the user's profile
// folders themselves can never be deleted through Reclaim.
//
// Paths are checked twice: as written, and as Windows really resolves them
// (8.3 short names expanded, junctions and symbolic links in any part of the
// path followed). Forms that Windows silently rewrites, such as NTFS stream
// suffixes ("dir::$INDEX_ALLOCATION") or names ending in a dot or space, are
// refused outright.

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var procGetFinalPathNameByHandleW = kernel32.NewProc("GetFinalPathNameByHandleW")

var rootSystemFiles = map[string]bool{
	"pagefile.sys": true, "hiberfil.sys": true, "swapfile.sys": true, "bootmgr": true, "bootnxt": true,
	"dumpstack.log": true, "dumpstack.log.tmp": true, "bootsect.bak": true,
}

var rootSystemDirs = map[string]bool{
	"system volume information": true, "recovery": true, "boot": true, "efi": true, "config.msi": true, "msocache": true,
	"perflogs": true, "inetpub": true, // often empty, but Windows security updates rely on inetpub being there
}

// under reports whether p is base or inside base (case-insensitive).
func under(p, base string) bool {
	if base == "" {
		return false
	}
	p, base = strings.ToLower(filepath.Clean(p)), strings.ToLower(filepath.Clean(base))
	return p == base || strings.HasPrefix(p, strings.TrimRight(base, `\`)+`\`)
}

// inside reports whether p is strictly inside root (case-insensitive).
func inside(p, root string) bool {
	p = filepath.Clean(p)
	root = strings.TrimRight(filepath.Clean(root), `\`)
	return len(p) > len(root)+1 && strings.EqualFold(p[:len(root)+1], root+`\`)
}

// finalPath asks Windows for the real path of an existing file or folder.
func finalPath(p string) (string, error) {
	u, err := syscall.UTF16PtrFromString(longPath(p))
	if err != nil {
		return "", err
	}
	const shareAll, openExisting, backupSemantics = 0x7, 3, 0x02000000
	h, err := syscall.CreateFile(u, 0, shareAll, nil, openExisting, backupSemantics, 0)
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(h)
	buf := make([]uint16, 512)
	for {
		n, _, e := procGetFinalPathNameByHandleW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		if n == 0 {
			return "", e
		}
		if int(n) < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]uint16, n+1)
	}
	s := syscall.UTF16ToString(buf)
	switch {
	case strings.HasPrefix(s, `\\?\UNC\`):
		return `\\` + s[8:], nil
	case strings.HasPrefix(s, `\\?\`):
		s = s[4:]
	}
	if len(filepath.VolumeName(s)) != 2 {
		return "", errString("no drive letter")
	}
	return filepath.Clean(s), nil
}

// realPath returns p as Windows resolves it. For a path that doesn't exist
// yet, the nearest existing parent is resolved and the rest appended. ok is
// false when a part of the path exists but can't be resolved.
func realPath(p string) (string, bool) {
	p = filepath.Clean(p)
	cur, rest := p, ""
	for {
		if r, err := finalPath(cur); err == nil {
			if rest != "" {
				r = filepath.Join(r, rest)
			}
			return r, true
		}
		if exists(cur) {
			return "", false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p, true // nothing on the path exists (e.g. a missing drive)
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// withReal adds the resolved form of every path that resolves differently.
func withReal(list []string) []string {
	out := append([]string(nil), list...)
	for _, d := range list {
		if d == "" {
			continue
		}
		if r, ok := realPath(d); ok && !strings.EqualFold(r, filepath.Clean(d)) {
			out = append(out, r)
		}
	}
	return out
}

var sysCache struct {
	sync.Mutex
	key  string
	dirs []string
}

// systemDirs are protected together with everything inside them.
func systemDirs() []string {
	var raw []string
	for _, k := range []string{"SystemRoot", "windir", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData", "CommonProgramFiles", "CommonProgramFiles(x86)"} {
		if v := os.Getenv(k); v != "" {
			raw = append(raw, v)
		}
	}
	key := strings.Join(raw, "|")
	sysCache.Lock()
	defer sysCache.Unlock()
	if sysCache.dirs == nil || sysCache.key != key {
		sysCache.key, sysCache.dirs = key, withReal(raw)
	}
	return sysCache.dirs
}

var exactOnce sync.Once
var exactList []string

// exactProtected are folders that may be emptied but never deleted themselves.
func exactProtected() []string {
	exactOnce.Do(func() {
		up := os.Getenv("USERPROFILE")
		sd := os.Getenv("SystemDrive") + `\`
		users := filepath.Join(sd, "Users")
		list := []string{users, up,
			filepath.Join(up, "AppData"), filepath.Join(up, `AppData\Local`), filepath.Join(up, `AppData\Roaming`), filepath.Join(up, `AppData\LocalLow`),
			os.Getenv("OneDrive"), os.Getenv("OneDriveConsumer"), os.Getenv("OneDriveCommercial"), os.Getenv("TEMP")}
		for _, e := range readDir(users) { // every profile, including Public and Default
			if e.dir {
				list = append(list, filepath.Join(users, e.name))
			}
		}
		for _, g := range knownFolderGUIDs {
			if p := knownFolder(g); p != "" {
				list = append(list, p)
			}
		}
		// The standard profile folders stay protected even after Windows or
		// OneDrive redirected the real known folder somewhere else.
		for _, n := range []string{"Desktop", "Documents", "Downloads", "Music", "Pictures", "Videos", "Favorites", "Contacts", "Links", "Saved Games", "Searches", "3D Objects", "OneDrive"} {
			list = append(list, filepath.Join(up, n))
		}
		exactList = withReal(list)
	})
	return exactList
}

var ownCache struct {
	sync.Mutex
	exeOnce sync.Once
	exe     []string
	dataKey string
	data    []string
}

// ownPaths returns Reclaim's exe and data folder, as written and resolved.
func ownPaths() (exe, data []string) {
	ownCache.exeOnce.Do(func() {
		if e, err := os.Executable(); err == nil {
			ownCache.exe = withReal([]string{e})
		}
	})
	d := dataDir()
	ownCache.Lock()
	defer ownCache.Unlock()
	if ownCache.data == nil || ownCache.dataKey != d {
		ownCache.dataKey, ownCache.data = d, withReal([]string{d})
	}
	return ownCache.exe, ownCache.data
}

// pathFormReason refuses path forms that Windows rewrites behind our back.
func pathFormReason(p string) string {
	if p == "" || strings.ContainsAny(p, "*?\"<>|") {
		return "Invalid path"
	}
	for _, r := range p {
		if r < 32 {
			return "Invalid path"
		}
	}
	if !filepath.IsAbs(p) {
		return "Not a full path"
	}
	p = filepath.Clean(p)
	vol := filepath.VolumeName(p)
	if len(vol) != 2 {
		return "Only local drive paths are supported"
	}
	if strings.Contains(p[2:], ":") {
		return "Invalid path (NTFS streams are not supported)"
	}
	for _, part := range strings.Split(strings.Trim(p[2:], `\`), `\`) {
		if part != "" && (strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ")) {
			return "Invalid path (a name ends with a dot or space)"
		}
	}
	return ""
}

// reasonFor checks one already-validated, clean, absolute path string.
func reasonFor(p string) string {
	vol := filepath.VolumeName(p)
	rest := strings.Trim(p[len(vol):], `\`)
	if rest == "" {
		return "A whole drive can't be deleted"
	}
	parts := strings.Split(rest, `\`)
	first := strings.ToLower(parts[0])
	if strings.HasPrefix(first, "$") || rootSystemDirs[first] {
		return "Windows system folder"
	}
	if len(parts) == 1 && rootSystemFiles[first] {
		return "Windows system file"
	}
	sys := systemDirs()
	for _, d := range sys {
		if under(p, d) {
			return "Windows and program folders are protected"
		}
	}
	exact := exactProtected()
	for _, d := range exact {
		if d != "" && strings.EqualFold(p, filepath.Clean(d)) {
			return "This folder itself is protected (you can delete what's inside)"
		}
	}
	// A folder that contains a protected folder (for example a folder that
	// holds a relocated Documents or Program Files) can't be deleted either.
	for _, list := range [][]string{sys, exact} {
		for _, d := range list {
			if d != "" && inside(d, p) {
				return "Contains a protected folder (" + filepath.Base(filepath.Clean(d)) + ")"
			}
		}
	}
	list, err := userProtected()
	if err != nil {
		return err.Error()
	}
	for _, d := range list {
		if under(p, d) {
			return "You protected this folder (Settings > Protected folders)"
		}
		if inside(d, p) {
			return "Contains a folder you protected (" + filepath.Base(d) + ")"
		}
	}
	exe, data := ownPaths()
	for _, e := range exe {
		if under(e, p) {
			return "Reclaim's own files"
		}
	}
	for _, d := range data {
		if under(p, d) || under(d, p) {
			return "Reclaim's own files"
		}
	}
	return ""
}

// quickReason is the string-only part of the guard. It is exact for paths
// produced by Reclaim's own walker (long names, links never entered) and is
// used to label search results; deletes always use protectedReason.
func quickReason(p string) string {
	if r := pathFormReason(p); r != "" {
		return r
	}
	return reasonFor(filepath.Clean(p))
}

// protectedReason returns why p may not be deleted, or "" if it may.
func protectedReason(p string) string {
	if r := pathFormReason(p); r != "" {
		return r
	}
	p = filepath.Clean(p)
	if r := reasonFor(p); r != "" {
		return r
	}
	rp, ok := realPath(p)
	if !ok {
		return "Could not check where this path really points"
	}
	if !strings.EqualFold(rp, p) {
		if len(filepath.VolumeName(rp)) != 2 {
			return "Points to a network or unmounted location"
		}
		if r := reasonFor(rp); r != "" {
			return r + " (reached through a link or short name)"
		}
	}
	return ""
}

// ---- known folders ----

var knownFolderGUIDs = map[string]string{
	"Desktop":   "B4BFCC3A-DB2C-424C-B029-7FE99A87C641",
	"Documents": "FDD39AD0-238F-46AF-ADB4-6C85480369C7",
	"Downloads": "374DE290-123F-4565-9164-39C4925E467B",
	"Music":     "4BD8D571-6D19-48D3-BE97-422220080E43",
	"Pictures":  "33E28130-4E1E-4676-835A-98395C3BC3BB",
	"Videos":    "18989B1D-99B5-455B-841C-AB7C74E4DDFC",
}

func parseGUID(s string) syscall.GUID {
	h := strings.ReplaceAll(s, "-", "")
	b := make([]byte, 16)
	for i := range b {
		var v byte
		for _, c := range h[2*i : 2*i+2] {
			v <<= 4
			switch {
			case c >= '0' && c <= '9':
				v |= byte(c - '0')
			case c >= 'A' && c <= 'F':
				v |= byte(c - 'A' + 10)
			case c >= 'a' && c <= 'f':
				v |= byte(c - 'a' + 10)
			}
		}
		b[i] = v
	}
	return syscall.GUID{
		Data1: uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]),
		Data2: uint16(b[4])<<8 | uint16(b[5]), Data3: uint16(b[6])<<8 | uint16(b[7]),
		Data4: [8]byte{b[8], b[9], b[10], b[11], b[12], b[13], b[14], b[15]},
	}
}

// knownFolder returns the real path of a Windows known folder (it may have been moved).
func knownFolder(guid string) string {
	g := parseGUID(guid)
	var p *uint16
	r, _, _ := procSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(&g)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if r != 0 || p == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return utf16PtrToString(p)
}

func downloadsFolder() string {
	if p := knownFolder(knownFolderGUIDs["Downloads"]); p != "" {
		return p
	}
	return filepath.Join(os.Getenv("USERPROFILE"), "Downloads")
}
