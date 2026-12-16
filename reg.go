package main

// Minimal registry helpers over advapi32 (standard library only).

import (
	"syscall"
	"unsafe"
)

var (
	advapi32            = syscall.NewLazyDLL("advapi32.dll")
	procRegEnumValueW   = advapi32.NewProc("RegEnumValueW")
	procRegSetValueExW  = advapi32.NewProc("RegSetValueExW")
	procRegCreateKeyExW = advapi32.NewProc("RegCreateKeyExW")
	procExpandEnvW      = kernel32.NewProc("ExpandEnvironmentStringsW")
)

const (
	regSZ       = 1
	regExpandSZ = 2
	regBinary   = 3
	keySetValue = 0x0002
)

type regValue struct {
	Name string
	Type uint32
	Data []byte
}

// regValues lists the values of a key (nil if the key doesn't exist).
func regValues(root syscall.Handle, path string) []regValue {
	p, _ := syscall.UTF16PtrFromString(path)
	var k syscall.Handle
	if syscall.RegOpenKeyEx(root, p, 0, syscall.KEY_READ, &k) != nil {
		return nil
	}
	defer syscall.RegCloseKey(k)
	name := make([]uint16, 16384)
	data := make([]byte, 64*1024)
	var out []regValue
	for i := uint32(0); ; i++ {
		nameLen, dataLen := uint32(len(name)), uint32(len(data))
		var typ uint32
		r, _, _ := procRegEnumValueW.Call(uintptr(k), uintptr(i), uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&nameLen)),
			0, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&dataLen)))
		if r == 234 { // ERROR_MORE_DATA: one oversized value must not hide the rest
			continue
		}
		if r != 0 { // ERROR_NO_MORE_ITEMS or an error
			break
		}
		out = append(out, regValue{Name: syscall.UTF16ToString(name[:nameLen]), Type: typ, Data: append([]byte(nil), data[:dataLen]...)})
	}
	return out
}

// regSetBinary writes a REG_BINARY value, creating the key if needed.
func regSetBinary(root syscall.Handle, path, name string, data []byte) error {
	p, _ := syscall.UTF16PtrFromString(path)
	var k syscall.Handle
	var disp uint32
	r, _, _ := procRegCreateKeyExW.Call(uintptr(root), uintptr(unsafe.Pointer(p)), 0, 0, 0, keySetValue, 0, uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&disp)))
	if r != 0 {
		return syscall.Errno(r)
	}
	defer syscall.RegCloseKey(k)
	n, _ := syscall.UTF16PtrFromString(name)
	r, _, _ = procRegSetValueExW.Call(uintptr(k), uintptr(unsafe.Pointer(n)), 0, regBinary, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

// regString decodes REG_SZ / REG_EXPAND_SZ data.
func regString(v regValue) string {
	if v.Type != regSZ && v.Type != regExpandSZ {
		return ""
	}
	u := make([]uint16, len(v.Data)/2)
	for i := range u {
		u[i] = uint16(v.Data[2*i]) | uint16(v.Data[2*i+1])<<8
	}
	return syscall.UTF16ToString(u)
}

// expandEnv expands %VAR% references the way Windows does.
func expandEnv(s string) string {
	src, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return s
	}
	buf := make([]uint16, 32768)
	n, _, _ := procExpandEnvW.Call(uintptr(unsafe.Pointer(src)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || int(n) > len(buf) {
		return s
	}
	return syscall.UTF16ToString(buf[:n])
}
