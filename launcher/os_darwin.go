//go:build darwin && release

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The Mac version. It works like the Linux one: its page opens in a Chromium browser as a window of its own, or in
// whatever browser there is. build-mac.sh puts it into NTNH Launcher.app.

const javaFile = "java"

func init() {
	eng.exe = "Freesm Launcher.app/Contents/MacOS/freesmlauncher"
	eng.builds = []engineBuild{
		{"3.1.0", "1020d1638e9ad986182daac32a35b47720c7bfbefd388bad394e4c72128d76cd"},
		{"3.0.0", "4419666a23622f6081cef3633190e6e8d029759c3424bc3aa241decdda6bd041"},
	}
	engineURL = func(v string) string {
		return "https://github.com/FreesmTeam/FreesmLauncher/releases/download/" + v + "/FreesmLauncher-macOS-" + v + ".zip"
	}
	// ditto keeps the links, the permissions and the parts of the signature that a Mac app needs.
	unzipApp = func(zip, dest string) error {
		if b, err := exec.Command("/usr/bin/ditto", "-x", "-k", zip, dest).CombinedOutput(); err != nil {
			logf("ditto: %v %s", err, b)
			return errors.New("the download could not be unpacked")
		}
		return nil
	}
	javaCheck = func(v string) error {
		if v == "8" && runtime.GOARCH == "arm64" && exec.Command("/usr/bin/arch", "-x86_64", "/usr/bin/true").Run() != nil {
			return errors.New("This Mac needs Rosetta to run Minecraft 1.7.10. Open Terminal, run softwareupdate --install-rosetta, then try again.")
		}
		return nil
	}
	javaBuilds["8"] = struct{ url, sum string }{"https://github.com/adoptium/temurin8-binaries/releases/download/jdk8u514-b01/OpenJDK8U-jre_x64_mac_hotspot_8u514b01.tar.gz", "5690d86985a82616ce20befdf9d8d920460acca63e2eeacd37b5fff0b8b2c734"}
	arch, sum, sum25 := "x64", "10cee6ba4cd83fd4613a3f0bb3ef9dddd68c68d5f3ccfcc7e456707c9e1eafe0", "fac7e81bba96b45cfc3381dbc8bbca6ffd129e3e30aed70493245b61dde7d639"
	if runtime.GOARCH == "arm64" { // Java 8 has no such build and runs through Rosetta
		arch, sum, sum25 = "aarch64", "848feb1906c7de79de4f8391636042193fbd46eff86e26299506c4656f62c260", "70adbb3ce5cf924c8b60dd84272fdd5fba6d021014aa0c1f5cf66a198bd270c5"
	}
	javaBuilds["21"] = struct{ url, sum string }{"https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jre_" + arch + "_mac_hotspot_21.0.13.1_2.tar.gz", sum}
	javaBuilds["25"] = struct{ url, sum string }{"https://github.com/adoptium/temurin25-binaries/releases/download/jdk-25.0.5.1%2B2/OpenJDK25U-jre_" + arch + "_mac_hotspot_25.0.5.1_2.tar.gz", sum25}
}

func userHome() string {
	h, err := os.UserHomeDir()
	if err != nil {
		h = "."
	}
	return h
}

func dataHome() string  { return filepath.Join(userHome(), "Library", "Application Support") }
func homeDir() string   { return filepath.Join(dataHome(), appName+" Data") }
func downloads() string { return filepath.Join(userHome(), "Downloads") }

// script runs a line of AppleScript. The words go in as arguments, so nothing in them can be taken for a command.
func script(code string, args ...string) (string, error) {
	b, err := exec.Command("/usr/bin/osascript", append([]string{"-e", "on run argv", "-e", code, "-e", "end run"}, args...)...).Output()
	return strings.TrimRight(string(b), "\r\n"), err
}

func fatal(s string) {
	logf("fatal: %s", s)
	os.Stderr.WriteString(s + "\n")
	script(`display alert (item 1 of argv) message (item 2 of argv) as critical`, appName, s)
}

// ---- the window ----

type window struct {
	mu  sync.Mutex
	cmd *exec.Cmd
}

func (w *window) minimize() {}
func (w *window) restore()  {}
func (w *window) close() {
	w.mu.Lock()
	c := w.cmd
	w.mu.Unlock()
	if c != nil {
		c.Process.Signal(syscall.SIGTERM)
		time.Sleep(700 * time.Millisecond)
	}
	os.Exit(0)
}

type browser struct{ exe, data string }

// browsers lists the Chromium kind, which can show a page as a window of its own.
func browsers() (l []browser) {
	for _, n := range []string{"Google Chrome", "Chromium", "Brave Browser", "Microsoft Edge", "Vivaldi"} {
		for _, d := range []string{"/Applications", filepath.Join(userHome(), "Applications")} {
			if p := filepath.Join(d, n+".app", "Contents", "MacOS", n); exists(p) {
				l = append(l, browser{p, filepath.Join(homeDir(), "window")})
				break
			}
		}
	}
	return
}

var lock *os.File // kept for as long as the launcher runs: the lock goes when the file is closed

func showWindow(a *App, url string) {
	// One launcher at a time: a second start shows the first one again.
	addr := filepath.Join(homeDir(), "address")
	var err error
	lock, err = os.OpenFile(filepath.Join(homeDir(), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err == nil && syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		if b, err := os.ReadFile(addr); err == nil {
			openPath(strings.TrimSpace(string(b)))
		}
		return
	}
	os.Remove(addr)
	os.WriteFile(addr, []byte(url), 0o600)
	defer os.Remove(addr)
	for _, b := range browsers() {
		c := exec.Command(b.exe, "--app="+url, "--user-data-dir="+b.data, "--window-size=1180,760", "--no-first-run", "--no-default-browser-check", "--class=ntnh-launcher")
		at := time.Now()
		if err := c.Start(); err != nil {
			logf("%s: %v", b.exe, err)
			continue
		}
		a.win.mu.Lock()
		a.win.cmd = c
		a.win.mu.Unlock()
		err := c.Wait()
		lived := time.Since(at)
		a.win.mu.Lock()
		a.win.cmd = nil
		a.win.mu.Unlock()
		for i := 0; i < 20 && err == nil && a.asked.Load() == 0; i++ { // one that was open already may still be loading it
			time.Sleep(500 * time.Millisecond)
		}
		if a.asked.Load() == 0 {
			logf("%s did not show the page: %v", b.exe, err)
			continue
		}
		if lived > 8*time.Second {
			for a.busy() {
				time.Sleep(time.Second)
			}
			return
		}
		a.stayWhileSeen() // it handed the page to a browser that was open already
		return
	}
	logf("no Chromium browser, using the usual one")
	openPath(url)
	os.Stdout.WriteString("The launcher is open in your browser. If it is not, open this address:\n" + url + "\n")
	a.stayWhileSeen()
}

// stayWhileSeen returns some time after the page was closed. Browsers slow a hidden page down to one call a minute.
func (a *App) stayWhileSeen() {
	begin := time.Now().Unix()
	for {
		time.Sleep(5 * time.Second)
		if last := max(begin, a.asked.Load()); time.Now().Unix()-last > 180 && !a.busy() {
			if e, g := running(a.now().root); !e && !g {
				return
			}
		}
	}
}

func openPath(p string) {
	c := exec.Command("/usr/bin/open", p)
	if err := c.Start(); err != nil {
		logf("open %s: %v", p, err)
		return
	}
	go c.Wait()
}

func reveal(p string) {
	c := exec.Command("/usr/bin/open", "-R", p)
	if c.Start() == nil {
		go c.Wait()
	}
}

func localFolder(p string) bool {
	for _, d := range []string{"/System", "/Library", "/private", "/tmp", "/var", "/dev", "/usr", "/bin"} {
		if inside(p, d) {
			return false
		}
	}
	return true
}

func pickFolder(a *App, title string) (string, error) {
	p, err := script(`return POSIX path of (choose folder with prompt (item 1 of argv))`, title)
	var x *exec.ExitError
	if errors.As(err, &x) && strings.Contains(string(x.Stderr), "-128") { // closed without picking
		return "", nil
	}
	if err != nil {
		return "", errors.New("The folder window could not be opened.")
	}
	return p, nil
}

// siteWindow: the mod sites open in the browser, and watchDownloads does the rest.
func (a *App) siteWindow(u string) bool { return false }

// ---- the computer ----

func totalRAM() int {
	b, _ := exec.Command("/usr/sbin/sysctl", "-n", "hw.memsize").Output()
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return int(n >> 20)
}

func freeSpace(p string) int64 {
	for !exists(p) && filepath.Dir(p) != p {
		p = filepath.Dir(p)
	}
	var s syscall.Statfs_t
	if syscall.Statfs(p, &s) != nil {
		return 0
	}
	return int64(s.Bavail) * int64(s.Bsize)
}

type Drive struct {
	Letter string `json:"letter"`
	Free   int64  `json:"free"`
	Path   string `json:"path"`
}

func drives() []Drive {
	p := installRoot("Home")
	return []Drive{{"Home", freeSpace(p), p}}
}

func installRoot(l string) string {
	if l != "Home" {
		return ""
	}
	return filepath.Join(dataHome(), appName)
}

func instanceFolders() []string {
	return []string{
		filepath.Join(dataHome(), "PrismLauncher", "instances"),
		filepath.Join(dataHome(), "ModrinthApp", "profiles"),
		filepath.Join(userHome(), "Documents", "curseforge", "minecraft", "Instances"),
	}
}

// ---- the engine and the game ----

type proc struct {
	pid  int
	game bool
}

// procs lists what runs from this install: Java in its folder or in the game's is the game, anything from the engine folder is the engine.
func procs(root string) (l []proc) {
	if root == "" {
		return
	}
	roots := []string{root}
	if r, err := filepath.EvalSymlinks(root); err == nil && r != root {
		roots = append(roots, r)
	}
	b, _ := exec.Command("/bin/ps", "-axww", "-o", "pid=,comm=").Output()
	for _, x := range strings.Split(string(b), "\n") {
		id, exe, ok := strings.Cut(strings.TrimSpace(x), " ")
		pid, err := strconv.Atoi(id)
		if !ok || err != nil {
			continue
		}
		exe = strings.TrimSpace(exe)
		cwd := ""
		if filepath.Base(exe) == javaFile && !strings.HasPrefix(exe, filepath.Join(root, "java")+"/") {
			cwd = cwdOf(id)
		}
		for _, r := range roots {
			if strings.HasPrefix(exe, filepath.Join(r, "java")+"/") || strings.HasPrefix(cwd, filepath.Join(r, "instances")+"/") {
				l = append(l, proc{pid, true})
				break
			} else if strings.HasPrefix(exe, filepath.Join(r, "engine")+"/") {
				l = append(l, proc{pid, false})
				break
			}
		}
	}
	return
}

// cwdOf is the folder a program works in. The game works in its own folder, whichever Java runs it.
func cwdOf(pid string) string {
	b, _ := exec.Command("/usr/sbin/lsof", "-a", "-p", pid, "-d", "cwd", "-Fn").Output()
	for _, l := range strings.Split(string(b), "\n") {
		if p, ok := strings.CutPrefix(l, "n"); ok {
			return p
		}
	}
	return ""
}

var procCache struct {
	mu   sync.Mutex
	at   time.Time
	root string
	e, g bool
}

func running(root string) (engine, game bool) {
	c := &procCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if root == c.root && time.Since(c.at) < 900*time.Millisecond {
		return c.e, c.g
	}
	for _, p := range procs(root) {
		engine, game = engine || !p.game, game || p.game
	}
	c.at, c.root, c.e, c.g = time.Now(), root, engine, game
	return
}

func forgetProcs() {
	procCache.mu.Lock()
	procCache.at = time.Time{}
	procCache.mu.Unlock()
}

func gameRunning(root string) bool {
	forgetProcs()
	_, g := running(root)
	return g
}

func endAll(root string, game bool) {
	for _, s := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		for i := 0; i < 30; i++ {
			left := false
			for _, p := range procs(root) {
				if p.game == game {
					left = true
					if i == 0 {
						syscall.Kill(p.pid, s)
					}
				}
			}
			if !left {
				forgetProcs()
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	forgetProcs()
}

func endEngine(root string) { endAll(root, false) }
func endGame(root string)   { endAll(root, true) }

// The windows of other programs are not looked at, because macOS would ask the player for permission. leftoverWait makes
// up for it with patience, and engineOpen takes a running engine for an open one.
const leftoverWait = 120

func engineWindow(root string) bool { return false }
func engineOpen(root string) bool   { e, _ := running(root); return e }
func gameWindow(root string) bool   { return false }

const signInHint = ". If you closed it, press Stop"

func gameSince(root string) (at time.Time) {
	for _, p := range procs(root) {
		if !p.game {
			continue
		}
		c := exec.Command("/bin/ps", "-o", "lstart=", "-p", strconv.Itoa(p.pid))
		c.Env = append(os.Environ(), "LC_ALL=C")
		b, _ := c.Output()
		if t, err := time.ParseInLocation("Mon Jan _2 15:04:05 2006", strings.TrimSpace(string(b)), time.Local); err == nil && t.After(at) {
			at = t
		}
	}
	return
}

// settleIn puts a copy of the app into the player's own Applications folder.
func settleIn(root string, menu bool) {
	exe, err := os.Executable()
	if err != nil || !menu {
		return
	}
	app, _, ok := strings.Cut(exe, ".app/Contents/MacOS/")
	if !ok {
		return
	}
	app += ".app"
	to := filepath.Join(userHome(), "Applications", appName+".app")
	if app == to || strings.HasPrefix(app, "/Applications/") || exists(to) {
		return
	}
	os.MkdirAll(filepath.Dir(to), 0o755)
	if b, err := exec.Command("/usr/bin/ditto", app, to).CombinedOutput(); err != nil {
		logf("copy app: %v %s", err, b)
	}
}
