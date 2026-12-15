package main

import (
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var (
	procGetLogicalDrives      = kernel32.NewProc("GetLogicalDrives")
	procGetDriveTypeW         = kernel32.NewProc("GetDriveTypeW")
	procGetVolumeInformationW = kernel32.NewProc("GetVolumeInformationW")
)

type Drive struct {
	Letter    string `json:"letter"`
	Root      string `json:"root"`
	Label     string `json:"label"`
	FS        string `json:"fs"`
	Free      uint64 `json:"free"`
	Total     uint64 `json:"total"`
	System    bool   `json:"system"`
	Removable bool   `json:"removable"`
}

func systemDrive() string {
	if d := os.Getenv("SystemDrive"); d != "" {
		return strings.ToUpper(d[:1])
	}
	return "C"
}

// listDrives returns fixed and removable drives that are ready.
func listDrives() []Drive {
	mask, _, _ := procGetLogicalDrives.Call()
	var out []Drive
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		letter := string(rune('A' + i))
		root := letter + `:\`
		rp, _ := syscall.UTF16PtrFromString(root)
		t, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(rp)))
		if t != 2 && t != 3 { // DRIVE_REMOVABLE, DRIVE_FIXED
			continue
		}
		free, total := diskSpace(root)
		if total == 0 {
			continue // e.g. empty card reader
		}
		label := make([]uint16, 261)
		fs := make([]uint16, 261)
		procGetVolumeInformationW.Call(uintptr(unsafe.Pointer(rp)), uintptr(unsafe.Pointer(&label[0])), 261, 0, 0, 0, uintptr(unsafe.Pointer(&fs[0])), 261)
		out = append(out, Drive{Letter: letter, Root: root, Label: syscall.UTF16ToString(label), FS: syscall.UTF16ToString(fs),
			Free: free, Total: total, System: letter == systemDrive(), Removable: t == 2})
	}
	return out
}
