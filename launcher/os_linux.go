//go:build linux && release

package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The Linux version. It is one program without any libraries: its page opens in a Chromium browser as a window of its
// own, or in whatever browser there is. Build it with build-linux.sh

const javaFile = "java"

func init() {
	eng.exe = "FreesmLauncher" // the start script of the portable package
	eng.builds = []engineBuild{
		{"3.1.0", "91130ca4d286729bf63e50a9f9cd51fbf88bfae51981758732ca2d6e772922a6"},
		{"3.0.0", "c015bda5da96a37d62992691c934acee708d5c60ec9f53abc66096b551b9274d"},
	}
	engineURL = func(v string) string {
		return "https://github.com/FreesmTeam/FreesmLauncher/releases/download/" + v + "/FreesmLauncher-Linux-Qt6-Portable-" + v + ".tar.gz"
	}
	javaBuilds["8"] = struct{ url, sum string }{"https://github.com/adoptium/temurin8-binaries/releases/download/jdk8u514-b01/OpenJDK8U-jre_x64_linux_hotspot_8u514b01.tar.gz", "b3e38dc60261a548fe83d297bf6faf7880f1b84f7d48e5741f3c6f3c3021cd4d"}
	javaBuilds["21"] = struct{ url, sum string }{"https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jre_x64_linux_hotspot_21.0.13.1_2.tar.gz", "18f44fab9065217f3ba61d0eef8a7b5f3c3713aa7293001b0d4ac10ede3850f0"}
	javaBuilds["25"] = struct{ url, sum string }{"https://github.com/adoptium/temurin25-binaries/releases/download/jdk-25.0.5.1%2B2/OpenJDK25U-jre_x64_linux_hotspot_25.0.5.1_2.tar.gz", "2edef9e4f81ec5ee426d023336d4cfbd7b4644e99884e7a73a6a867b70b17acf"}
}

func userHome() string {
	h, err := os.UserHomeDir()
	if err != nil {
		h = "."
	}
	return h
}

func dataHome() string {
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(userHome(), ".local", "share")
}

func homeDir() string { return filepath.Join(dataHome(), appName+" Data") }

func userDir(key, usual string) string {
	b, _ := os.ReadFile(filepath.Join(userHome(), ".config", "user-dirs.dirs"))
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), key+"="); ok {
			if v = strings.Replace(strings.Trim(v, `"`), "$HOME", userHome(), 1); filepath.IsAbs(v) {
				return v
			}
		}
	}
	return filepath.Join(userHome(), usual)
}

func downloads() string { return userDir("XDG_DOWNLOAD_DIR", "Downloads") }

func have(names ...string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func fatal(s string) {
	logf("fatal: %s", s)
	os.Stderr.WriteString(s + "\n")
	if p := have("zenity"); p != "" {
		exec.Command(p, "--error", "--no-markup", "--title", appName, "--text", s).Run()
	} else if p := have("kdialog"); p != "" {
		exec.Command(p, "--title", appName, "--error", s).Run()
	}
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

// browsers lists the Chromium kind, which can show a page as a window of its own. data is a folder it may write to.
func browsers() (l []browser) {
	for _, n := range []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser", "brave-browser", "brave", "microsoft-edge-stable", "microsoft-edge", "vivaldi-stable", "vivaldi"} {
		p := have(n)
		if p == "" {
			continue
		}
		data := filepath.Join(homeDir(), "window")
		if strings.HasPrefix(p, "/snap/") {
			data = filepath.Join(userHome(), "snap", filepath.Base(p), "common", "ntnh-launcher") // the only place it sees
		}
		l = append(l, browser{p, data})
	}
	for _, id := range []string{"com.google.Chrome", "org.chromium.Chromium", "com.brave.Browser", "com.microsoft.Edge", "com.vivaldi.Vivaldi"} {
		for _, d := range []string{"/var/lib/flatpak/exports/bin", filepath.Join(userHome(), ".local/share/flatpak/exports/bin")} {
			if p := filepath.Join(d, id); exists(p) {
				l = append(l, browser{p, filepath.Join(userHome(), ".var", "app", id, "data", "ntnh-launcher")})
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
	x := have("xdg-open")
	if x == "" {
		logf("no xdg-open for %s", p)
		return
	}
	c := exec.Command(x, p)
	if err := c.Start(); err != nil {
		logf("open %s: %v", p, err)
		return
	}
	go c.Wait()
}

func reveal(p string) { openPath(filepath.Dir(p)) }

func localFolder(p string) bool {
	for _, d := range []string{"/proc", "/sys", "/dev", "/run/user", "/tmp", "/boot"} {
		if inside(p, d) {
			return false
		}
	}
	return true
}

func pickFolder(a *App, title string) (string, error) {
	var c *exec.Cmd
	if p := have("kdialog"); p != "" && strings.Contains(os.Getenv("XDG_CURRENT_DESKTOP"), "KDE") {
		c = exec.Command(p, "--title", title, "--getexistingdirectory", userHome())
	} else if p := have("zenity", "qarma", "matedialog"); p != "" {
		c = exec.Command(p, "--file-selection", "--directory", "--title", title)
	} else if p := have("kdialog"); p != "" {
		c = exec.Command(p, "--title", title, "--getexistingdirectory", userHome())
	} else {
		return "", errors.New("Picking a folder needs the program zenity or kdialog. Install one of them, then try again.")
	}
	b, err := c.Output()
	if err != nil {
		var x *exec.ExitError
		if errors.As(err, &x) && x.ExitCode() == 1 { // closed
			return "", nil
		}
		return "", errors.New("The folder window could not be opened.")
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

// ---- the computer ----

func totalRAM() int {
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "MemTotal:" {
			n, _ := strconv.Atoi(f[1])
			return n / 1024
		}
	}
	return 0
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
	h := userHome()
	return []string{
		filepath.Join(dataHome(), "PrismLauncher", "instances"),
		filepath.Join(h, ".var/app/org.prismlauncher.PrismLauncher/data/PrismLauncher/instances"),
		filepath.Join(dataHome(), "ModrinthApp", "profiles"),
		filepath.Join(h, ".var/app/com.modrinth.ModrinthApp/data/ModrinthApp/profiles"),
		filepath.Join(h, "Documents", "curseforge", "minecraft", "Instances"),
		filepath.Join(h, "curseforge", "minecraft", "Instances"),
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
	if r, err := filepath.EvalSymlinks(root); err == nil { // the system gives real paths
		root = r
	}
	d, _ := os.ReadDir("/proc")
	for _, e := range d {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		x, err := os.Readlink(filepath.Join("/proc", e.Name(), "exe"))
		if err != nil {
			continue
		}
		x = strings.TrimSuffix(x, " (deleted)") // it was updated while it runs
		cwd := ""
		if filepath.Base(x) == javaFile {
			cwd, _ = os.Readlink(filepath.Join("/proc", e.Name(), "cwd"))
		}
		if strings.HasPrefix(x, filepath.Join(root, "java")+"/") || strings.HasPrefix(cwd, filepath.Join(root, "instances")+"/") {
			l = append(l, proc{pid, true})
		} else if strings.HasPrefix(x, filepath.Join(root, "engine")+"/") {
			l = append(l, proc{pid, false})
		}
	}
	return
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

// Linux does not let one program see the windows of another. leftoverWait makes up for it with patience, and engineOpen
// takes a running engine for an open one; closing its window without signing in is answered with Stop.
const leftoverWait = 120

func engineWindow(root string) bool { return false }
func engineOpen(root string) bool   { e, _ := running(root); return e }
func gameWindow(root string) bool   { return false }

const signInHint = ". If you closed it, press Stop"

func gameSince(root string) (at time.Time) {
	boot := int64(0)
	if f, err := os.Open("/proc/stat"); err == nil {
		for s := bufio.NewScanner(f); s.Scan(); {
			if v, ok := strings.CutPrefix(s.Text(), "btime "); ok {
				boot, _ = strconv.ParseInt(v, 10, 64)
			}
		}
		f.Close()
	}
	for _, p := range procs(root) {
		b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(p.pid), "stat"))
		if err != nil || !p.game {
			continue
		}
		f := strings.Fields(string(b)[strings.LastIndexByte(string(b), ')')+1:])
		if len(f) > 19 {
			n, _ := strconv.ParseInt(f[19], 10, 64) // in hundredths of a second since the computer started
			if t := time.Unix(boot+n/100, 0); t.After(at) {
				at = t
			}
		}
	}
	return
}

// settleIn copies the launcher into its install folder and puts it in the app menu.
func settleIn(root string, menu bool) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	to := filepath.Join(root, appName)
	if exe != to {
		if err := copyFile(exe, to); err != nil {
			logf("copy launcher: %v", err)
			return
		}
	}
	os.Chmod(to, 0o755)
	if !menu {
		return
	}
	icon := filepath.Join(root, "launcher", "icon.png")
	if b, err := embedded.ReadFile("assets/art/icon.png"); err == nil {
		os.WriteFile(icon, b, 0o644)
	}
	q := `"` + strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`).Replace(to) + `"`
	d := filepath.Join(dataHome(), "applications")
	os.MkdirAll(d, 0o755)
	s := "[Desktop Entry]\nType=Application\nName=" + appName + "\nComment=Nuclear Tech: New Horizons\nExec=" + q + "\nIcon=" + icon + "\nCategories=Game;\nStartupWMClass=ntnh-launcher\n"
	if err := os.WriteFile(filepath.Join(d, "ntnh-launcher.desktop"), []byte(s), 0o644); err != nil {
		logf("app menu: %v", err)
	}
}

// siteWindow: the mod sites open in the browser, and watchDownloads does the rest.
func (a *App) siteWindow(u string) bool { return false }
