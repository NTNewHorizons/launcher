//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")

	pShowWindow   = user32.NewProc("ShowWindow")
	pSetFore      = user32.NewProc("SetForegroundWindow")
	pMessageBox   = user32.NewProc("MessageBoxW")
	pEnumWindows  = user32.NewProc("EnumWindows")
	pIsVisible    = user32.NewProc("IsWindowVisible")
	pFindWindow   = user32.NewProc("FindWindowW")
	pPostMessage  = user32.NewProc("PostMessageW")
	pMemStatus    = kernel32.NewProc("GlobalMemoryStatusEx")
	pCoCreate     = ole32.NewProc("CoCreateInstance")
	pCoInit       = ole32.NewProc("CoInitializeEx")
	pDwmAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

const javaFile = "javaw.exe"

var windowTitle = appName

func homeDir() string {
	d, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		d = os.Getenv("LOCALAPPDATA")
	}
	return filepath.Join(d, appName+" Data")
}

func downloads() string {
	d, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0)
	if err != nil {
		d = homeDir()
	}
	return d
}

func u16(s string) uintptr { p, _ := windows.UTF16PtrFromString(s); return uintptr(unsafe.Pointer(p)) }

func fatal(s string) {
	logf("fatal: %s", s)
	pMessageBox.Call(0, u16(s), u16(windowTitle), 0x10)
}

type window struct {
	mu sync.Mutex
	h  uintptr
	w  webview2.WebView
}

func (w *window) show(cmd uintptr) {
	w.mu.Lock()
	h := w.h
	w.mu.Unlock()
	if h != 0 {
		pShowWindow.Call(h, cmd)
	}
}
func (w *window) minimize() { w.show(6) }
func (w *window) restore() {
	w.show(9)
	if w.h != 0 {
		pSetFore.Call(w.h)
	}
}
func (w *window) close() {
	if w.h != 0 {
		pPostMessage.Call(w.h, 0x10, 0, 0)
	} else {
		os.Exit(0) // the Edge fallback has no window of our own to close
	}
}

func showWindow(a *App, url string) {
	// One launcher at a time: a second start brings the first one forward.
	name, _ := windows.UTF16PtrFromString("Local\\NTNHLauncherSingle")
	if _, err := windows.CreateMutex(nil, false, name); err == windows.ERROR_ALREADY_EXISTS {
		if h, _, _ := pFindWindow.Call(0, u16(windowTitle)); h != 0 {
			pShowWindow.Call(h, 9)
			pSetFore.Call(h)
			return
		}
	}
	runtime.LockOSThread()
	scale := 1.0
	if d := user32.NewProc("GetDpiForSystem"); d.Find() == nil {
		if v, _, _ := d.Call(); v >= 96 {
			scale = float64(v) / 96
		}
	}
	px := func(n int) int { return int(float64(n) * scale) }
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  filepath.Join(homeDir(), "window"),
		WindowOptions: webview2.WindowOptions{
			Title: windowTitle, Width: uint(px(1180)), Height: uint(px(760)), IconId: 2, Center: true,
		},
	})
	if w == nil {
		fallbackWindow(a, url)
		return
	}
	defer w.Destroy()
	h := uintptr(w.Window())
	a.win.mu.Lock()
	a.win.h, a.win.w = h, w
	a.win.mu.Unlock()
	dark := int32(1)
	pDwmAttribute.Call(h, 20, uintptr(unsafe.Pointer(&dark)), 4)
	caption := uint32(0x14181d) // BGR of the launcher's own dark brown
	pDwmAttribute.Call(h, 35, uintptr(unsafe.Pointer(&caption)), 4)
	w.SetSize(px(940), px(620), webview2.HintMin)
	w.Navigate(url)
	w.Run()
}

// fallbackWindow is for PCs without the WebView2 runtime: Edge can show the same page.
func fallbackWindow(a *App, url string) {
	logf("no WebView2, using Edge")
	for _, d := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
		e := filepath.Join(d, "Microsoft", "Edge", "Application", "msedge.exe")
		if d == "" || !exists(e) {
			continue
		}
		c := exec.Command(e, "--app="+url, "--user-data-dir="+filepath.Join(homeDir(), "edge"), "--window-size=1180,760", "--no-first-run")
		if c.Start() == nil {
			c.Wait()
			for a.busy() {
				time.Sleep(time.Second)
			}
			return
		}
	}
	fatal("This PC is missing a Windows part that shows the launcher window.\n\nInstall \"WebView2 Runtime\" from Microsoft, then open the launcher again.")
}

func totalRAM() int {
	var m struct {
		length, load                          uint32
		total, avail, tp, ap, tv, av, aextend uint64
	}
	m.length = uint32(unsafe.Sizeof(m))
	if r, _, _ := pMemStatus.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0
	}
	return int(m.total >> 20)
}

func freeSpace(p string) int64 {
	for !exists(p) && filepath.Dir(p) != p {
		p = filepath.Dir(p)
	}
	q, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0
	}
	var free uint64
	if windows.GetDiskFreeSpaceEx(q, &free, nil, nil) != nil {
		return 0
	}
	return int64(free)
}

type Drive struct {
	Letter string `json:"letter"`
	Free   int64  `json:"free"`
	Path   string `json:"path"`
}

func fixedDrives() (l []string) {
	mask, _ := windows.GetLogicalDrives()
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		r := string(rune('A'+i)) + `:\`
		p, _ := windows.UTF16PtrFromString(r)
		if windows.GetDriveType(p) == windows.DRIVE_FIXED {
			l = append(l, r)
		}
	}
	return
}

func drives() []Drive {
	res := []Drive{}
	for _, r := range fixedDrives() {
		if f := freeSpace(r); f > 1<<30 {
			res = append(res, Drive{r[:1], f, installRoot(r[:1])})
		}
	}
	return res
}

func installRoot(letter string) string {
	if len(letter) != 1 || letter[0] < 'A' || letter[0] > 'Z' {
		return ""
	}
	local, _ := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if local != "" && strings.EqualFold(local[:1], letter) {
		return filepath.Join(local, appName)
	}
	return letter + `:\` + appName
}

func instanceFolders() []string {
	home, _ := os.UserHomeDir()
	roam := os.Getenv("APPDATA")
	l := []string{
		filepath.Join(home, "curseforge", "minecraft", "Instances"),
		filepath.Join(home, "Documents", "curseforge", "minecraft", "Instances"),
		filepath.Join(roam, "PrismLauncher", "instances"),
		filepath.Join(roam, "ModrinthApp", "profiles"),
		filepath.Join(roam, "com.modrinth.theseus", "profiles"),
	}
	for _, d := range fixedDrives() {
		for _, x := range []string{`Curseforge\Instances`, `Curseforge\minecraft\Instances`, `Games\Curseforge\Instances`, `PrismLauncher\instances`} {
			l = append(l, d+x)
		}
	}
	return l
}

func openPath(p string) {
	q, _ := windows.UTF16PtrFromString(p)
	verb, _ := windows.UTF16PtrFromString("open")
	if err := windows.ShellExecute(0, verb, q, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		logf("open %s: %v", p, err)
	}
}

func reveal(p string) {
	c := exec.Command("explorer.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + p + `"`}
	c.Start()
}

var procCache struct {
	mu   sync.Mutex
	at   time.Time
	root string
	e, g bool
}

func gameRunning(root string) bool {
	procCache.mu.Lock()
	procCache.at = time.Time{}
	procCache.mu.Unlock()
	_, g := running(root)
	return g
}

// running looks for the engine and for the game of this install.
func running(root string) (engine, game bool) {
	c := &procCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if root == c.root && time.Since(c.at) < 900*time.Millisecond {
		return c.e, c.g
	}
	defer func() { c.at, c.root, c.e, c.g = time.Now(), root, engine, game }()
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	pre := strings.ToLower(root) + `\`
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		n := strings.ToLower(windows.UTF16ToString(e.ExeFile[:]))
		if !isEngine(n) && n != "java.exe" && n != "javaw.exe" {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID)
		if err != nil {
			continue
		}
		buf := make([]uint16, 1024)
		l := uint32(len(buf))
		err = windows.QueryFullProcessImageName(h, 0, &buf[0], &l)
		windows.CloseHandle(h)
		if err != nil {
			continue
		}
		if p := windows.UTF16ToString(buf[:l]); !isEngine(n) {
			game = game || isGame(root, e.ProcessID, p)
		} else if strings.HasPrefix(strings.ToLower(p), pre) {
			engine = true
		}
	}
	return
}

// isEngine also knows the Prism Launcher of older installs, which may still run when it is replaced.
func isEngine(exe string) bool {
	return strings.EqualFold(exe, eng.exe) || strings.EqualFold(exe, oldEngineExe)
}

func engineOf(root, path string) bool {
	return isEngine(filepath.Base(path)) && strings.EqualFold(filepath.Dir(path), filepath.Join(root, "engine"))
}

// endEngine ends the engine started from this install, and nothing else.
func endEngine(root string) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if !isEngine(windows.UTF16ToString(e.ExeFile[:])) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, e.ProcessID)
		if err != nil {
			continue
		}
		buf := make([]uint16, 1024)
		l := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &l) == nil && engineOf(root, windows.UTF16ToString(buf[:l])) {
			windows.TerminateProcess(h, 0)
			windows.WaitForSingleObject(h, 3000)
		}
		windows.CloseHandle(h)
	}
	procCache.mu.Lock()
	procCache.at = time.Time{}
	procCache.mu.Unlock()
}

var enumWindows struct {
	mu    sync.Mutex
	match func(pid uint32, path string) bool
	found bool
	once  sync.Once
	cb    uintptr
}

// engineWindow tells whether the engine from this install shows a window.
func engineWindow(root string) bool {
	return windowOf(func(_ uint32, p string) bool { return engineOf(root, p) })
}

// isGame knows a Java from this install by its path, and the player's own Java by the folder it works in.
func isGame(root string, pid uint32, exe string) bool {
	exe = strings.ToLower(exe)
	if !strings.HasSuffix(exe, `\java.exe`) && !strings.HasSuffix(exe, `\javaw.exe`) {
		return false
	}
	if strings.HasPrefix(exe, strings.ToLower(root)+`\`) {
		return true
	}
	d := cwdOf(pid)
	return d != "" && inside(d, filepath.Join(root, "instances"))
}

// cwdOf reads the folder a program works in from its memory, because Windows has no other way to ask.
func cwdOf(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	// Addresses in the other program stay plain numbers: as pointers they could upset Go's garbage collector.
	var info [6]uintptr // PROCESS_BASIC_INFORMATION, the second is the PEB
	if windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) != nil || info[1] == 0 {
		return ""
	}
	var params uintptr
	var dir struct { // UNICODE_STRING
		size, max uint16
		text      uintptr
	}
	if windows.ReadProcessMemory(h, info[1]+unsafe.Offsetof(windows.PEB{}.ProcessParameters), (*byte)(unsafe.Pointer(&params)), unsafe.Sizeof(params), nil) != nil || params == 0 {
		return ""
	}
	if windows.ReadProcessMemory(h, params+unsafe.Offsetof(windows.RTL_USER_PROCESS_PARAMETERS{}.CurrentDirectory), (*byte)(unsafe.Pointer(&dir)), unsafe.Sizeof(dir), nil) != nil || dir.size < 2 {
		return ""
	}
	buf := make([]uint16, dir.size/2)
	if windows.ReadProcessMemory(h, dir.text, (*byte)(unsafe.Pointer(&buf[0])), uintptr(len(buf))*2, nil) != nil {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// gameWindow tells whether Minecraft from this install shows a window.
func gameWindow(root string) bool {
	return windowOf(func(pid uint32, p string) bool { return isGame(root, pid, p) })
}

// eachGame calls f with every Java that runs the game of this install.
func eachGame(root string, access uint32, f func(windows.Handle)) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if n := strings.ToLower(windows.UTF16ToString(e.ExeFile[:])); n != "java.exe" && n != "javaw.exe" {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|access, false, e.ProcessID)
		if err != nil {
			continue
		}
		buf := make([]uint16, 1024)
		l := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &l) == nil && isGame(root, e.ProcessID, windows.UTF16ToString(buf[:l])) {
			f(h)
		}
		windows.CloseHandle(h)
	}
}

// gameSince is when the newest Java that runs this game was started.
func gameSince(root string) (at time.Time) {
	eachGame(root, 0, func(h windows.Handle) {
		var c, x, k, u windows.Filetime
		if windows.GetProcessTimes(h, &c, &x, &k, &u) == nil {
			if t := time.Unix(0, c.Nanoseconds()); t.After(at) {
				at = t
			}
		}
	})
	return
}

// endGame ends Minecraft started from this install, and no other Java.
func endGame(root string) {
	eachGame(root, windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, func(h windows.Handle) {
		windows.TerminateProcess(h, 0)
		windows.WaitForSingleObject(h, 5000)
	})
	procCache.mu.Lock()
	procCache.at = time.Time{}
	procCache.mu.Unlock()
}

func windowOf(match func(pid uint32, path string) bool) bool {
	e := &enumWindows
	e.mu.Lock()
	defer e.mu.Unlock()
	e.once.Do(func() {
		e.cb = syscall.NewCallback(func(h, _ uintptr) uintptr {
			if v, _, _ := pIsVisible.Call(h); v == 0 {
				return 1
			}
			var pid uint32
			windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
			p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
			if err != nil {
				return 1
			}
			buf := make([]uint16, 1024)
			l := uint32(len(buf))
			err = windows.QueryFullProcessImageName(p, 0, &buf[0], &l)
			windows.CloseHandle(p)
			if err == nil && enumWindows.match(pid, windows.UTF16ToString(buf[:l])) {
				enumWindows.found = true
				return 0
			}
			return 1
		})
	})
	e.match, e.found = match, false
	pEnumWindows.Call(e.cb, 0)
	return e.found
}

// settleIn copies the launcher into its install folder and makes the shortcuts.
func settleIn(root string, desktop bool) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	to := filepath.Join(root, appName+".exe")
	if !strings.EqualFold(exe, to) {
		if err := copyFile(exe, to); err != nil {
			logf("copy launcher: %v", err)
			return
		}
	}
	if d, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0); err == nil {
		if err := shortcut(filepath.Join(d, appName+".lnk"), to, root); err != nil {
			logf("start menu shortcut: %v", err)
		}
	}
	if desktop {
		if d, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0); err == nil {
			if err := shortcut(filepath.Join(d, appName+".lnk"), to, root); err != nil {
				logf("desktop shortcut: %v", err)
			}
		}
	}
}

func shortcut(lnk, target, dir string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pCoInit.Call(0, 2)
	clsid := windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidLink := windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidFile := windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	type vtbl [32]uintptr
	type obj struct{ v *vtbl }
	hr := func(r uintptr) error {
		if int32(r) < 0 {
			return syscall.Errno(r)
		}
		return nil
	}
	var link, file *obj
	r, _, _ := pCoCreate.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iidLink)), uintptr(unsafe.Pointer(&link)))
	if err := hr(r); err != nil {
		return err
	}
	call := func(o *obj, i int, args ...uintptr) error {
		r, _, _ := syscall.SyscallN(o.v[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
		return hr(r)
	}
	defer call(link, 2)
	// IShellLinkW: 7 SetDescription, 9 SetWorkingDirectory, 17 SetIconLocation, 20 SetPath
	if err := call(link, 20, u16(target)); err != nil {
		return err
	}
	call(link, 9, u16(dir))
	call(link, 7, u16("Nuclear Tech: New Horizons"))
	call(link, 17, u16(target), 0)
	if err := call(link, 0, uintptr(unsafe.Pointer(&iidFile)), uintptr(unsafe.Pointer(&file))); err != nil {
		return err
	}
	defer call(file, 2)
	return call(file, 6, u16(lnk), 1) // IPersistFile::Save
}

// Closing the sign-in window can be seen here.
const leftoverWait, signInHint = 8, ""

func engineOpen(root string) bool { return engineWindow(root) }
