package main

// Thin wrappers over the Windows APIs Reclaim needs (standard library only).

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	procGetDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
	procSHEmptyRecycleBinW   = shell32.NewProc("SHEmptyRecycleBinW")
	procSHFileOperationW     = shell32.NewProc("SHFileOperationW")
	procSHGetKnownFolderPath = shell32.NewProc("SHGetKnownFolderPath")
	procShellExecuteW        = shell32.NewProc("ShellExecuteW")
	procCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
)

// diskSpace returns free and total bytes of the volume holding path.
func diskSpace(path string) (free, total uint64) {
	p, _ := syscall.UTF16PtrFromString(path)
	var avail, tot, totFree uint64
	procGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&tot)), uintptr(unsafe.Pointer(&totFree)))
	return avail, tot
}

// emptyRecycleBin empties the Recycle Bin of every drive without prompts.
func emptyRecycleBin() {
	const noConfirm, noProgress, noSound = 0x1, 0x2, 0x4
	procSHEmptyRecycleBinW.Call(0, 0, noConfirm|noProgress|noSound)
}

type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

// recycle moves files/folders to the Recycle Bin in a single shell operation.
// Items too big for the bin make Windows ask first (FOF_WANTNUKEWARNING).
func recycle(paths ...string) error {
	var from []uint16
	for _, p := range paths {
		if strings.ContainsAny(p, "*?") { // the shell would treat these as wildcards
			return errString("invalid path")
		}
		u, err := syscall.UTF16FromString(p)
		if err != nil {
			return err
		}
		from = append(from, u...) // includes the NUL terminator
	}
	if len(from) == 0 {
		return nil
	}
	from = append(from, 0) // the list ends with a double NUL
	const foDelete = 3
	const fofSilent, fofNoConfirmation, fofAllowUndo, fofNoErrorUI, fofWantNukeWarning = 0x4, 0x10, 0x40, 0x400, 0x4000
	op := shFileOpStruct{wFunc: foDelete, pFrom: &from[0], fFlags: fofSilent | fofNoConfirmation | fofAllowUndo | fofNoErrorUI | fofWantNukeWarning}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 {
		return syscall.Errno(r)
	}
	if op.fAnyOperationsAborted != 0 {
		return errString("cancelled")
	}
	return nil
}

type errString string

func (e errString) Error() string { return string(e) }

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	var buf []uint16
	for ptr := unsafe.Pointer(p); ; ptr = unsafe.Add(ptr, 2) {
		c := *(*uint16)(ptr)
		if c == 0 {
			break
		}
		buf = append(buf, c)
	}
	return syscall.UTF16ToString(buf)
}

// isAdmin: only an elevated process can open the raw physical disk.
func isAdmin() bool {
	f, err := os.Open(`\\.\PHYSICALDRIVE0`)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// runElevated starts exe with a UAC prompt. It fails if the user says no.
func runElevated(exe, args string) error {
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exe)
	params, _ := syscall.UTF16PtrFromString(args)
	r, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(params)), 0, 1)
	if r <= 32 {
		return errString("the administrator prompt was cancelled")
	}
	return nil
}

func hiddenCmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return c
}

// showInExplorer opens Explorer with the item selected.
func showInExplorer(path string) {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	cmd.Start()
}

// openShell opens a URL or a settings page such as ms-settings:storagesense.
func openShell(target string) {
	exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
}

// showInExplorerFolder opens a folder or shell location such as shell:RecycleBinFolder.
func showInExplorerFolder(p string) { exec.Command("explorer.exe", p).Start() }

// running process names (lower case, without .exe), cached for 3 seconds.
var procCache struct {
	sync.Mutex
	at    time.Time
	names map[string]bool
}

func runningProcs() map[string]bool {
	procCache.Lock()
	defer procCache.Unlock()
	if time.Since(procCache.at) < 3*time.Second && procCache.names != nil {
		return procCache.names
	}
	names := map[string]bool{}
	out, err := hiddenCmd("tasklist", "/fo", "csv", "/nh").Output()
	if err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if i := strings.Index(line, `","`); i > 1 {
				n := strings.ToLower(strings.TrimSuffix(strings.Trim(line[:i], `"`), ".exe"))
				names[n] = true
			}
		}
	}
	procCache.names, procCache.at = names, time.Now()
	return names
}
