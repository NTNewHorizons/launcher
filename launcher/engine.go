package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	_ "embed"
)

// Freesm Launcher (GPL-3.0), a fork of Prism Launcher, is downloaded from its own GitHub page and does the
// Microsoft sign-in, the Minecraft and Forge files, and the actual start of the game. See prism.go.

//go:embed assets/ntnh-quickjoin.jar
var quickJoinBytes []byte

// These are set where Windows does it differently.
var (
	engineURL func(version string) string  // the package for this system: on Linux and the Mac
	javaCheck func(v string) error         // whether this computer can run that Java: on the Mac
	unzipApp  func(zip, dest string) error // unpacks a zip that holds a Mac app
)

func (a *App) engineExe() string { return filepath.Join(a.root, "engine", eng.exe) }

func engineFrom(b engineBuild) string {
	if engineURL != nil {
		return engineURL(b.version)
	}
	return b.url()
}

func (a *App) engineVersionFile() string { return filepath.Join(a.root, "engine", "version.txt") }

// engineVersion is the version this launcher put in the install. It is empty when the program is missing, and for the
// Prism Launcher of older installs, which has no such file.
func (a *App) engineVersion() string {
	if !exists(a.engineExe()) {
		return ""
	}
	b, _ := os.ReadFile(a.engineVersionFile())
	return strings.TrimSpace(string(b))
}

// ensureEngine gets the engine when the one in the install is not the version this launcher wants.
func (a *App) ensureEngine(ctx context.Context, t *Task) error {
	have := a.engineVersion()
	if have == eng.builds[0].version {
		return nil
	}
	err := a.getEngine(ctx, t, have)
	if err != nil && have != "" && ctx.Err() == nil && exists(a.engineExe()) { // another version still starts the game
		logf("%s stays at %s: %v", eng.name, have, err)
		return nil
	}
	return err
}

func (a *App) getEngine(ctx context.Context, t *Task, have string) error {
	if e, g := running(a.root); g || e && engineWindow(a.root) {
		return errors.New("The launcher has to replace the program that starts the game. Close Minecraft and " + eng.name + " or Prism Launcher, then try again.")
	} else if e {
		endEngine(a.root)
	}
	tmp := a.own("engine.zip")
	if err := os.MkdirAll(a.own(), 0o755); err != nil {
		return err
	}
	defer os.Remove(tmp)
	var err error
	for _, b := range eng.builds {
		if b.version == have {
			return nil
		}
		t.Stage("Downloading "+eng.name+", which starts the game", "bytes", 0)
		if err = download(ctx, engineFrom(b), tmp, t.Add); err == nil {
			if h, e := hashFile(tmp, sha256.New()); e != nil || !strings.EqualFold(h, b.sum) {
				return errors.New("the " + eng.name + " download arrived damaged; try again")
			}
			if err := unpack(tmp, filepath.Join(a.root, "engine"), eng.exe); err != nil {
				return err
			}
			os.Remove(filepath.Join(a.root, "engine", "portable.txt")) // it is told where its folder is; the start script on Linux would name another
			return os.WriteFile(a.engineVersionFile(), []byte(b.version+"\n"), 0o644)
		}
		var he *httpError
		if !errors.As(err, &he) || he.code != 404 {
			return err
		}
	}
	return err
}

// unpack extracts a zip, dropping the folders above the file named by anchor.
func unpack(zipPath, dest, anchor string) error {
	if isGzip(zipPath) {
		return unpackTar(zipPath, dest, anchor)
	}
	if unzipApp != nil {
		next := dest + ".new"
		os.RemoveAll(next)
		if err := unzipApp(zipPath, next); err != nil {
			return err
		}
		if !exists(filepath.Join(next, anchor)) {
			return fmt.Errorf("the download does not contain %s", anchor)
		}
		return swapIn(next, dest)
	}
	z, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer z.Close()
	pre, ok := "", false
	for _, f := range z.File {
		if p, is := strings.CutSuffix(f.Name, anchor); is && (p == "" || strings.HasSuffix(p, "/")) {
			pre, ok = p, true
			break
		}
	}
	if !ok {
		return fmt.Errorf("the download does not contain %s", anchor)
	}
	next := dest + ".new"
	os.RemoveAll(next)
	for _, f := range z.File {
		p, in := strings.CutPrefix(f.Name, pre)
		if !in || p == "" || strings.HasSuffix(p, "/") {
			continue
		}
		if !safeRel(p) {
			return errors.New("the download holds a file with an unsafe name")
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		to := filepath.Join(next, filepath.FromSlash(p))
		if err = os.MkdirAll(filepath.Dir(to), 0o755); err == nil {
			var o *os.File
			if o, err = os.Create(to); err == nil {
				_, err = io.Copy(o, r)
				if e := o.Close(); err == nil {
					err = e
				}
			}
		}
		r.Close()
		if err != nil {
			return err
		}
	}
	return swapIn(next, dest)
}

// swapIn puts a new folder in place of the old one. The old one is moved away whole, so a failure never leaves half of one.
func swapIn(next, dest string) error {
	old := dest + ".old"
	os.RemoveAll(old)
	if err := replaceFile(dest, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the folder %s is in use; close Minecraft and try again", dest)
	}
	if err := replaceFile(next, dest); err != nil {
		os.Rename(old, dest)
		return err
	}
	os.RemoveAll(old)
	return nil
}

func (a *App) javaExe(v string) string {
	return filepath.Join(a.root, "java", v, "bin", javaFile)
}

// Java comes straight from Eclipse Temurin's GitHub releases. Asking api.adoptium.net for the newest one first
// left players unable to start whenever that site limited requests.
var javaBuilds = map[string]struct{ url, sum string }{
	"8":  {"https://github.com/adoptium/temurin8-binaries/releases/download/jdk8u514-b01/OpenJDK8U-jre_x64_windows_hotspot_8u514b01.zip", "24c1162da5716dc261a57544a9a97ab302f5b3bd425ebea68769a39a29af3efe"},
	"21": {"https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jre_x64_windows_hotspot_21.0.13.1_2.zip", "e15ee1e54a5a3b38027a09cedfa87bc3348d7dd3ce50866dd3d9671d7fffc6c1"},
	"25": {"https://github.com/adoptium/temurin25-binaries/releases/download/jdk-25.0.5.1%2B2/OpenJDK25U-jre_x64_windows_hotspot_25.0.5.1_2.zip", "3260a1b9899f30ac80d737daafc053042c525249f52d066101fbf81d78d73f25"},
}

func (a *App) ensureJava(ctx context.Context, t *Task, v string) error {
	if javaCheck != nil {
		if err := javaCheck(v); err != nil {
			return err
		}
	}
	if exists(a.javaExe(v)) {
		return nil
	}
	b, ok := javaBuilds[v]
	if !ok {
		return errors.New("no Java " + v + " download was found")
	}
	t.Stage("Downloading Java "+v, "bytes", 0)
	tmp := a.own("java.zip")
	if err := os.MkdirAll(a.own(), 0o755); err != nil {
		return err
	}
	if err := download(ctx, b.url, tmp, t.Add); err != nil {
		return err
	}
	defer os.Remove(tmp)
	if h, err := hashFile(tmp, sha256.New()); err != nil || !strings.EqualFold(h, b.sum) {
		return errors.New("the Java download arrived damaged; try again")
	}
	return unpack(tmp, filepath.Join(a.root, "java", v), "bin/"+javaFile)
}

// modernJava tells whether lwjgl3ify is on, which moves the game to a newer Java.
func (a *App) modernJava() bool {
	for p, on := range a.scan() {
		if on && isModern(p) {
			return true
		}
	}
	return false
}

const prismTheme = `{"name":"NTNH","widgets":"Fusion","qssFilePath":"themeStyle.css","colors":{"Window":"#1d1814","WindowText":"#f3e6d3","Base":"#15110e","AlternateBase":"#221b15","ToolTipBase":"#2b2119","ToolTipText":"#f3e6d3","Text":"#f3e6d3","Button":"#33261a","ButtonText":"#ffa02e","BrightText":"#ff5a36","Link":"#ff8c00","Highlight":"#ff8c00","HighlightedText":"#1a120a","fadeColor":"#1d1814","fadeAmount":0.5}}`
const prismCSS = `QPushButton{background:#33261a;color:#ffa02e;border:2px solid #57493c;padding:6px 14px}QPushButton:hover{border-color:#ff8c00}QPushButton:default{background:#ff8c00;color:#1a120a;border-color:#ffb04d}QToolTip{color:#f3e6d3;background:#2b2119;border:1px solid #57493c}`

// setINI changes keys of a [General] ini file and leaves the rest alone.
func setINI(p string, set map[string]string, once map[string]string) error {
	b, _ := os.ReadFile(p)
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")), "\n")
	if strings.TrimSpace(lines[0]) == "" {
		lines = []string{"[General]"}
	} else if !strings.HasPrefix(lines[0], "[") {
		lines = append([]string{"[General]"}, lines...)
	}
	end := len(lines)
	at := map[string]int{}
	for i, l := range lines[1:] {
		if strings.HasPrefix(l, "[") {
			end = i + 1
			break
		}
		if k, _, ok := strings.Cut(l, "="); ok {
			at[k] = i + 1
		}
	}
	var add []string
	for k, v := range once {
		if _, ok := at[k]; !ok {
			add = append(add, k+"="+v)
		}
	}
	for k, v := range set {
		if i, ok := at[k]; ok {
			lines[i] = k + "=" + v
		} else {
			add = append(add, k+"="+v)
		}
	}
	out := append(append(append([]string{}, lines[:end]...), add...), lines[end:]...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p+".tmp", []byte(strings.Join(out, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	return replaceFile(p+".tmp", p)
}

func iniQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// prepare writes everything the engine needs to know about the game.
func (a *App) prepare() error {
	theme := filepath.Join(a.root, "themes", "ntnh")
	if err := os.MkdirAll(filepath.Join(theme, "resources"), 0o755); err != nil {
		return err
	}
	os.WriteFile(filepath.Join(theme, "theme.json"), []byte(prismTheme), 0o644)
	os.WriteFile(filepath.Join(theme, "themeStyle.css"), []byte(prismCSS), 0o644)
	// Without these files it asks to copy the data of a Prism Launcher the player has elsewhere.
	for _, n := range []string{"PineconeMC", "Prism Launcher", "PolyMC", "MultiMC"} {
		if p := filepath.Join(a.root, n+"_nomigrate.txt"); !exists(p) {
			os.WriteFile(p, nil, 0o644)
		}
	}
	cfg := filepath.Join(a.root, eng.cfg)
	if old := filepath.Join(a.root, oldEngineCfg); !exists(cfg) && exists(old) { // keeps settings such as a proxy
		if err := copyFile(old, cfg); err != nil {
			return err
		}
	}
	host, _ := os.Hostname()
	if err := setINI(cfg, map[string]string{
		"AutomaticJavaDownload": "false", "AutomaticJavaSwitch": "false", "IgnoreJavaWizard": "true",
		"UserAskedAboutAutomaticJavaDownload": "true", "ShowConsole": "false", "ShowConsoleOnError": "true",
		"InstanceDir": "instances", "LastHostname": host,
		"FlameKeyShouldBeFetchedOnStartup": "false", // else its first start asks for a CurseForge key
	}, map[string]string{
		"ConfigVersion": "1.3", "Language": "en_US", "ApplicationTheme": "ntnh", "IconTheme": "flat_white",
		"SelectedInstance": a.instance(),
	}); err != nil {
		return err
	}
	inst := filepath.Dir(a.game())
	ram := a.st.Settings.RAM
	extra := splitArgs(a.st.Settings.ExtraJavaArgs)
	args := oldArgs(extra)
	modern := a.modernJava()
	outer := ram
	if modern {
		outer = 1024 // the first Java only starts the second one
		args = starterArgs(extra)
	}
	slash := func(p string) string { return filepath.ToSlash(p) }
	if err := setINI(filepath.Join(inst, "instance.cfg"), map[string]string{
		"InstanceType": "OneSix", "name": strings.ReplaceAll(a.instance(), "-", " "), "OverrideMemory": "true", "MinMemAlloc": "512", "MaxMemAlloc": fmt.Sprint(outer),
		"LowMemWarning": "false", "OverrideJavaLocation": "true", "JavaPath": slash(a.oldJava()), "IgnoreJavaCompatibility": "true",
		"OverrideJavaArgs": "true", "JvmArgs": iniQuote(joinArgs(args)),
		"UseOptimizedJvmArgs": "false", "GarbageCollectorPreset": "None", // else it adds its own after ours
	}, map[string]string{"ConfigVersion": "1.3", "iconKey": "default"}); err != nil {
		return err
	}
	pack := filepath.Join(inst, "mmc-pack.json")
	if !exists(pack) {
		if err := os.WriteFile(pack, []byte(`{"formatVersion":1,"components":[{"uid":"net.minecraft","version":"1.7.10","important":true},{"uid":"net.minecraftforge","version":"10.13.4.1614"}]}`), 0o644); err != nil {
			return err
		}
	}
	a.windowIcon(!modern)
	if modern {
		a.calmLoading()
		cfg := map[string]any{}
		p := a.disk("config/lwjgl3ify-relauncher.json")
		readJSON(p, &cfg)
		for k, v := range map[string]any{"minMemoryMB": 1024, "allowDebugger": false, "waitForDebugger": false} {
			if _, ok := cfg[k]; !ok {
				cfg[k] = v
			}
		}
		cfg["garbageCollector"] = "Custom" // the options below name it
		cfg["customOptions"] = modernArgs(a.modernMajor(), extra)
		cfg["javaInstallationsCache"] = []string{a.modernExe()}
		cfg["javaInstallation"] = 0
		cfg["maxMemoryMB"] = ram
		cfg["hideSettingsOnLaunch"] = true
		cfg["forwardLogs"] = true // otherwise it opens a console window of its own
		b, _ := json.MarshalIndent(cfg, "", "  ")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return err
		}
	}
	jar := a.disk(quickJoinJar)
	if b, err := os.ReadFile(jar); err != nil || string(b) != string(quickJoinBytes) {
		if err := os.MkdirAll(filepath.Dir(jar), 0o755); err != nil {
			return err
		}
		return os.WriteFile(jar, quickJoinBytes, 0o644)
	}
	return nil
}

func (a *App) joinFile() string { return a.disk("ntnh-quickjoin.txt") }

// play starts the game, optionally straight into a world or server.
func (a *App) play(ctx context.Context, t *Task, j *Joined) (any, error) {
	if !a.installed() {
		return nil, errors.New("NTNH is not installed yet.")
	}
	if gameRunning(a.root) {
		return nil, errors.New("Minecraft is already running.")
	}
	var newTest any
	if a.test {
		if a.st.PackVersion == "" {
			return nil, errors.New("Pick a test version first.")
		}
		if err := a.sortWorlds(); err != nil {
			return nil, err
		}
		r, err := a.freshTest(ctx, t)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			logf("test version: %v", err) // play what is there
		} else if r != nil {
			newTest = r
		}
	}
	if err := a.ensureEngine(ctx, t); err != nil {
		return nil, err
	}
	if err := a.checkPicked(); err != nil {
		return nil, err
	}
	if err := a.ensureOldJava(ctx, t); err != nil {
		return nil, err
	}
	res := map[string]any{"report": newTest}
	if err := a.readyModern(ctx, t); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		logf("modern java: %v", err)
		res["note"] = "Modern Java could not be downloaded, so the game starts without it this time."
	}
	t.Stage("Starting Minecraft", "", 0)
	a.settleOpenEdits(true)
	a.reviewSign() // notes what HBM's lists say now, before the game can write new ones
	if err := a.prepare(); err != nil {
		return nil, err
	}
	if len(a.accountList()) == 0 {
		ok, err := a.signIn(ctx, t)
		if err != nil {
			return nil, err
		}
		if !ok {
			return map[string]any{"note": "Minecraft did not start, because no Microsoft account is signed in yet. Press Play to try again."}, nil
		}
		t.Stage("Starting Minecraft", "", 0)
	}
	os.Remove(a.joinFile())
	if j != nil {
		if j.Kind == "server" {
			ad, err := cleanAddr(j.ID)
			if err != nil {
				return nil, err
			}
			j.ID = ad
		} else if !safeRel("saves/"+j.ID) || strings.Contains(j.ID, "/") || !exists(a.disk("saves/"+j.ID+"/level.dat")) {
			return nil, errors.New("That world is gone. Refresh the list.")
		}
		line := func(s string) string { return strings.NewReplacer("\n", " ", "\r", " ").Replace(s) }
		if err := os.WriteFile(a.joinFile(), []byte(fmt.Sprintf("%s\n%s\n%s\n%d\n", j.Kind, line(j.ID), line(j.Name), time.Now().UnixMilli())), 0o644); err != nil {
			return nil, err
		}
		j.At = time.Now()
		a.mu.Lock()
		a.st.Last = j
		a.save()
		a.mu.Unlock()
	}
	a.ended.Store(false)
	logged, before := a.logEnd(), time.Now()
	args := []string{"-d", a.root, "-l", a.instance()}
	p := a.player()
	// Not -o for an offline account: it stops the engine from downloading the game files.
	if p.name != "" && (p.offline || p.name == a.st.Settings.Account) {
		if err := a.putFirst(p); err != nil {
			return nil, err
		}
		args = append(args, "-a", p.name)
	}
	cmd := exec.Command(a.engineExe(), args...)
	cmd.Dir = filepath.Join(a.root, "engine")
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start the game engine: %w", err)
	}
	go cmd.Wait()
	started := time.Now()
	for time.Since(started) < 30*time.Second && ctx.Err() == nil {
		if e, g := running(a.root); e || g {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	go a.watchGame(before, logged)
	return res, nil
}

// watchHung ends a game that said goodbye and closed its window, but whose Java never went away. Without this the
// launcher would show Playing forever.
func (a *App) watchHung() {
	var quiet time.Time
	for {
		time.Sleep(3 * time.Second)
		if a.root == "" {
			continue
		}
		if _, g := running(a.root); !g || gameWindow(a.root) || !a.saidBye(gameSince(a.root)) {
			quiet = time.Time{}
			continue
		}
		if quiet.IsZero() {
			quiet = time.Now()
		}
		if time.Since(quiet) < 20*time.Second || a.savedSince(time.Now().Add(-15*time.Second)) {
			continue
		}
		logf("minecraft closed but its java stayed, so it was ended")
		a.ended.Store(true)
		endGame(a.root)
		quiet = time.Time{}
	}
}

// saidBye tells whether the last thing in the game's log is that it is closing.
func (a *App) saidBye(since time.Time) bool {
	f, err := os.Open(a.disk("logs/latest.log"))
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.ModTime().Before(since) { // from the time before
		return false
	}
	b := make([]byte, min(st.Size(), 4096))
	f.ReadAt(b, st.Size()-int64(len(b)))
	return bytes.Contains(b, []byte("[Client thread/INFO]: Stopping!"))
}

// savedSince tells whether a world was still being written.
func (a *App) savedSince(t time.Time) (yes bool) {
	filepath.WalkDir(a.disk("saves"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if i, err := d.Info(); err == nil && !d.IsDir() && i.ModTime().After(t) {
			yes = true
			return filepath.SkipAll
		}
		return nil
	})
	return
}

// watchGame gets the launcher out of the way once the game runs, and back when it closes.
func (a *App) watchGame(since time.Time, logged int64) {
	hid := false
	idle := 0
	for {
		time.Sleep(1500 * time.Millisecond)
		e, g := running(a.root)
		if g {
			idle = 0
			if !hid {
				hid = true
				switch a.st.Settings.OnLaunch {
				case "minimize":
					a.win.minimize()
				case "close":
					a.win.close()
					return
				}
			}
			continue
		}
		if !e {
			if idle++; idle > 3 {
				if hid && !a.ended.Load() && a.closedBadly(since, logged) {
					a.mu.Lock()
					a.crash = map[string]any{"at": time.Now().UnixMilli(), "modern": a.modernJava()}
					a.mu.Unlock()
				}
				if hid && a.st.Settings.OnLaunch == "minimize" {
					a.win.restore()
				}
				return
			}
		}
	}
}
