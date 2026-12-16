package main

// Thin wrappers over the Windows APIs Reclaim needs (standard library only).

import (
	"fmt"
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

// shellErrors explains the codes SHFileOperationW returns. They are its own
// list, not normal Windows error numbers.
var shellErrors = map[uintptr]string{
	0x02: "Not found", 0x03: "Not found", 0x05: "Access denied", 0x20: "In use by another program",
	0x78: "Access denied", 0x79: "The path is too long for the Recycle Bin (turn on \"Delete permanently\")",
	0x7C: "Invalid path", 0x402: "Not found", 0x4C7: "Cancelled", 0x81: "The name is too long for the Recycle Bin (turn on \"Delete permanently\")",
}

var errCancelled = errString("Cancelled")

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
	if r == 0x4C7 || op.fAnyOperationsAborted != 0 {
		return errCancelled
	}
	if r != 0 {
		if s := shellErrors[r]; s != "" {
			return errString(s)
		}
		return errString(fmt.Sprintf("Windows could not move it to the Recycle Bin (code %#x)", r))
	}
	return nil
}

// recycleAll recycles paths and returns why each one that is left failed.
// One bad item makes Windows give up on the rest of a batch, so whatever
// remains is tried again one by one.
func recycleAll(paths []string) map[string]string {
	fails := map[string]string{}
	var batch []string
	for _, p := range paths {
		if len(p) >= 259 { // the shell API stops at MAX_PATH
			fails[p] = shellErrors[0x79]
		} else {
			batch = append(batch, p)
		}
	}
	err := recycle(batch...)
	for _, p := range batch {
		if err == nil || !exists(p) {
			continue
		}
		if err == errCancelled || len(batch) == 1 {
			fails[p] = err.Error()
			continue
		}
		if e := recycle(p); e != nil {
			fails[p] = e.Error()
			if e == errCancelled {
				err = e
			}
		}
	}
	return fails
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

// isAdmin reports whether this process runs elevated.
func isAdmin() bool {
	var tok syscall.Token
	self, err := syscall.GetCurrentProcess()
	if err != nil || syscall.OpenProcessToken(self, syscall.TOKEN_QUERY, &tok) != nil {
		return false
	}
	defer tok.Close()
	const tokenElevation = 20
	var elevated, n uint32
	err = syscall.GetTokenInformation(tok, tokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &n)
	return err == nil && elevated != 0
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

// running process names (lower case, without .exe), cached for 2 seconds.
var procCache struct {
	sync.Mutex
	at    time.Time
	names map[string]bool
}

func runningProcs() map[string]bool {
	procCache.Lock()
	defer procCache.Unlock()
	if time.Since(procCache.at) < 2*time.Second && procCache.names != nil {
		return procCache.names
	}
	names := map[string]bool{}
	if snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0); err == nil {
		defer syscall.CloseHandle(snap)
		var pe syscall.ProcessEntry32
		pe.Size = uint32(unsafe.Sizeof(pe))
		for err = syscall.Process32First(snap, &pe); err == nil; err = syscall.Process32Next(snap, &pe) {
			names[strings.TrimSuffix(strings.ToLower(syscall.UTF16ToString(pe.ExeFile[:])), ".exe")] = true
		}
	}
	procCache.names, procCache.at = names, time.Now()
	return names
}
