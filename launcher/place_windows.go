package main

import (
	"errors"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// localFolder is for a folder on a drive with a letter that belongs to this computer.
func localFolder(p string) bool {
	v := filepath.VolumeName(p)
	if len(v) != 2 || v[1] != ':' {
		return false
	}
	r, err := windows.UTF16PtrFromString(v + `\`)
	if err != nil {
		return false
	}
	t := windows.GetDriveType(r)
	return t == windows.DRIVE_FIXED || t == windows.DRIVE_REMOVABLE
}

// pickFolder shows the folder window of Windows. The answer is empty when it is closed without picking.
func pickFolder(a *App, title string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil {
		defer windows.CoUninitialize()
	}
	bad := errors.New("The folder window could not be opened. Pick a drive instead.")
	clsid, _ := windows.GUIDFromString("{DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7}")
	iid, _ := windows.GUIDFromString("{D57C7288-D4AD-4768-BE02-9D969532D960}")
	var d *com
	if r, _, _ := pCoCreate.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&d))); int32(r) < 0 || d == nil {
		logf("folder window: %x", uint32(r))
		return "", bad
	}
	defer d.call(2)
	// IFileOpenDialog: 3 Show, 9 SetOptions, 17 SetTitle, 20 GetResult
	d.call(9, 0x20|0x40|0x800) // folders only, real ones, that exist
	if s, err := windows.UTF16PtrFromString(title); err == nil {
		d.call(17, uintptr(unsafe.Pointer(s)))
	}
	a.win.mu.Lock()
	h := a.win.h
	a.win.mu.Unlock()
	if r := uint32(d.call(3, h)); r == 0x800704C7 { // closed
		return "", nil
	} else if int32(r) < 0 {
		logf("folder window: %x", r)
		return "", bad
	}
	var it *com
	if int32(d.call(20, uintptr(unsafe.Pointer(&it)))) < 0 || it == nil {
		return "", bad
	}
	defer it.call(2)
	var s *uint16
	if int32(it.call(5, 0x80058000, uintptr(unsafe.Pointer(&s)))) < 0 || s == nil { // IShellItem::GetDisplayName, as a path
		return "", errors.New("That is not a folder on this computer. Pick another one.")
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(s))
	return windows.UTF16PtrToString(s), nil
}
