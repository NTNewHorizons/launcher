package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var programs = []string{appName + ".exe", "Uninstall.exe"}

func folder(id *windows.KNOWNFOLDERID) string { d, _ := windows.KnownFolderPath(id, 0); return d }

func homeDir() string {
	d := folder(windows.FOLDERID_LocalAppData)
	if d == "" {
		d = os.Getenv("LOCALAPPDATA")
	}
	return filepath.Join(d, appName+" Data")
}

// shortcuts are the launcher's own, and only when they lead to this install.
func shortcuts(root string) (l []string) {
	wide := &bytes.Buffer{}
	binary.Write(wide, binary.LittleEndian, utf16.Encode([]rune(strings.ToLower(root+`\`+appName+".exe"))))
	for _, d := range []string{folder(windows.FOLDERID_Programs), folder(windows.FOLDERID_Desktop)} {
		p := filepath.Join(d, appName+".lnk")
		b, err := os.ReadFile(p)
		if d == "" || err != nil {
			continue
		}
		low := func(b []byte) []byte { // plain letters only, so the bytes keep their places
			o := bytes.Clone(b)
			for i, c := range o {
				if c >= 'A' && c <= 'Z' {
					o[i] = c + 32
				}
			}
			return o
		}
		if b = low(b); bytes.Contains(b, low(wide.Bytes())) || bytes.Contains(b, low([]byte(root+`\`+appName+".exe"))) {
			l = append(l, p)
		}
	}
	return
}

// moveOut goes on from a copy in the temp folder, because Windows does not delete a program that is running.
func moveOut(exe, root string) bool {
	if len(os.Args) > 1 || !strings.HasPrefix(strings.ToLower(exe), strings.ToLower(root)+`\`) {
		return false
	}
	d, err := os.MkdirTemp("", "ntnh-uninstall-*")
	if err != nil {
		return false
	}
	b, err := os.ReadFile(exe)
	to := filepath.Join(d, "Uninstall.exe")
	if err != nil || os.WriteFile(to, b, 0o755) != nil {
		return false
	}
	c := exec.Command(to, "--root", root)
	c.Dir = d
	return c.Start() == nil
}

func running(root string) (l []string) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	pre := strings.ToLower(root) + `\`
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		n := windows.UTF16ToString(e.ExeFile[:])
		if n == "Uninstall.exe" {
			continue
		}
		mine := strings.EqualFold(n, appName+".exe")
		if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID); err == nil && !mine {
			buf := make([]uint16, 1024)
			k := uint32(len(buf))
			if windows.QueryFullProcessImageName(h, 0, &buf[0], &k) == nil {
				mine = strings.HasPrefix(strings.ToLower(windows.UTF16ToString(buf[:k])), pre)
			}
			windows.CloseHandle(h)
		}
		if !mine {
			continue
		}
		switch strings.ToLower(n) {
		case "java.exe", "javaw.exe":
			n = "Minecraft"
		default:
			n = strings.TrimSuffix(n, ".exe")
		}
		l = append(l, n)
	}
	return
}

// ---- the windows ----

var (
	pTaskDialog = windows.NewLazySystemDLL("comctl32.dll").NewProc("TaskDialogIndirect")
	pSend       = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW")
	pMessageBox = windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW")
	pModule     = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
)

const first = 100 // number of the first button; Cancel is 2

type dialog struct {
	head, text string
	opts       []option
	links      bool // big buttons with a note
	close      bool // a Close button instead of Cancel
	work       *atomic.Bool
}

func (d dialog) show() int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var alive []*uint16
	str := func(s string) uint64 {
		if s == "" {
			return 0
		}
		p, _ := windows.UTF16PtrFromString(s)
		alive = append(alive, p)
		return uint64(uintptr(unsafe.Pointer(p)))
	}
	var btn, cfg bytes.Buffer
	put := func(b *bytes.Buffer, v ...any) {
		for _, x := range v {
			binary.Write(b, binary.LittleEndian, x)
		}
	}
	for i, o := range d.opts {
		s := o.label
		if d.links && o.note != "" {
			s += "\n" + o.note
		}
		put(&btn, int32(first+i), str(s))
	}
	flags, common, cb := uint32(0x01000000|8), uint32(8), uint64(0) // as wide as its text, Esc works; Cancel
	if d.close {
		common = 0x20
	}
	if d.links {
		flags |= 0x10
	}
	if d.work != nil {
		flags, common = 0x01000000|0x400|0x800, 8
		cb = uint64(syscall.NewCallback(func(h, msg, w, l, _ uintptr) uintptr {
			switch msg {
			case 0:
				pSend.Call(h, 0x400+107, 1, 0) // the bar moves
				pSend.Call(h, 0x400+111, 2, 0) // no cancelling halfway
			case 4:
				if d.work.Load() {
					pSend.Call(h, 0x400+111, 2, 1)
					pSend.Call(h, 0x400+102, 2, 0)
				}
			case 2:
				if !d.work.Load() {
					return 1
				}
			}
			return 0
		}))
	}
	var btns uint64
	if btn.Len() > 0 {
		btns = uint64(uintptr(unsafe.Pointer(&btn.Bytes()[0])))
	}
	inst, _, _ := pModule.Call(0)
	put(&cfg, uint32(160), uint64(0), uint64(inst), flags, common, str(appName), uint64(2), str(d.head), str(d.text),
		uint32(len(d.opts)), btns, int32(2), uint32(0), uint64(0), int32(0), uint64(0), uint64(0), uint64(0), uint64(0),
		uint64(0), uint64(0), cb, uint64(0), uint32(0))
	b := cfg.Bytes()
	var got int32
	r := ^uintptr(0)
	if pTaskDialog.Find() == nil {
		r, _, _ = pTaskDialog.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&got)), 0, 0)
	}
	runtime.KeepAlive(alive)
	runtime.KeepAlive(btn)
	if r != 0 {
		return -2
	}
	return int(got) - first
}

func box(text string, flags uintptr) uintptr {
	t, _ := windows.UTF16PtrFromString(text)
	n, _ := windows.UTF16PtrFromString(appName)
	r, _, _ := pMessageBox.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(n)), flags)
	return r
}

func choose(head, text string, opts []option) int {
	n := dialog{head: head, text: text, opts: opts, links: opts[0].note != ""}.show()
	if n != -2 {
		return n
	}
	if len(opts) == 1 { // without the newer kind of window
		if box(head+"\n\n"+text, 0x1|0x30|0x100) == 1 {
			return 0
		}
		return -1
	}
	switch box(head+"\n\n"+text+"\n\nYes: "+opts[0].label+". "+opts[0].note+"\nNo: "+opts[1].label+". "+opts[1].note, 0x3|0x20) {
	case 6:
		return 0
	case 7:
		return 1
	}
	return -1
}

func say(head, text string) {
	if (dialog{head: head, text: text, close: true}).show() == -2 {
		box(strings.TrimSpace(head+"\n\n"+text), 0x40)
	}
}

func busy(head string, f func()) {
	var done atomic.Bool
	end := make(chan bool)
	go func() { f(); done.Store(true); close(end) }()
	dialog{head: head, work: &done}.show()
	<-end
}
