package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed ui assets/art assets/bg assets/licenses.txt assets/news.md
var embedded embed.FS

var (
	logMu   sync.Mutex
	logPath string
)

func logf(f string, v ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	if logPath == "" {
		fmt.Fprintf(os.Stderr, f+"\n", v...)
		return
	}
	if st, err := os.Stat(logPath); err == nil && st.Size() > 2<<20 {
		os.Rename(logPath, logPath+".old")
	}
	if o, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		fmt.Fprintf(o, time.Now().Format("2006-01-02 15:04:05 ")+f+"\n", v...)
		o.Close()
	}
}

type pointer struct {
	Root string `json:"root"`
}

func main() {
	home := homeDir()
	os.MkdirAll(home, 0o755)
	logPath = filepath.Join(home, "launcher.log")
	logf("NTNH Launcher %s", launcherVersion)
	waitForOld()
	a := &App{}
	var p pointer
	readJSON(filepath.Join(home, "where.json"), &p)
	if p.Root != "" && !exists(filepath.Join(p.Root, "launcher", "state.json")) {
		p.Root = "" // the drive is missing or the folder was deleted
	}
	// A copy started from inside an install always belongs to that install.
	if exe, err := os.Executable(); err == nil && exists(filepath.Join(filepath.Dir(exe), "launcher", "state.json")) {
		p.Root = filepath.Dir(exe)
	}
	if err := a.load(p.Root); err != nil {
		fatal("The launcher could not read its own files in " + p.Root + ".\n\n" + err.Error())
		return
	}
	if p.Root == "" {
		a.st.Settings = defaultSettings()
	}
	a.noteVersion()
	l, err := net.Listen("tcp", "127.0.0.1:"+testPort)
	if err != nil {
		fatal(err.Error())
		return
	}
	b := make([]byte, 24)
	rand.Read(b)
	token := hex.EncodeToString(b)
	if testToken != "" {
		token = testToken
	}
	base := fmt.Sprintf("http://%s/%s/", l.Addr(), token)
	go http.Serve(l, a.handler(l.Addr().String(), token))
	if len(os.Args) > 1 && strings.HasSuffix(strings.ToLower(os.Args[1]), ".ntnh") {
		pendingFile = os.Args[1]
	} else if !a.installed() {
		pendingFile = nearbySetup()
	}
	if a.root != "" {
		go a.clearLeftover()
		a.returnWorld()
	}
	go a.watchHung()
	showWindow(a, base)
}

var pendingFile string

// nearbySetup finds a setup file saved next to a freshly downloaded launcher.
func nearbySetup() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	l, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "*.ntnh"))
	sort.Slice(l, func(i, j int) bool {
		x, _ := os.Stat(l[i])
		y, _ := os.Stat(l[j])
		return x != nil && y != nil && x.ModTime().After(y.ModTime())
	})
	if len(l) > 0 {
		return l[0]
	}
	return ""
}

type apiFunc func(r *http.Request, in func(any) error) (any, error)

func (a *App) handler(host, token string) http.Handler {
	mux := http.NewServeMux()
	api := map[string]apiFunc{}
	a.routes(api)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		// Only the launcher window knows the token; other websites cannot guess or read it.
		p, ok := strings.CutPrefix(r.URL.Path, "/"+token+"/")
		if !ok || r.Host != host {
			http.NotFound(w, r)
			return
		}
		a.asked.Store(time.Now().Unix())
		if name, ok := strings.CutPrefix(p, "api/"); ok {
			f := api[name]
			if f == nil {
				http.NotFound(w, r)
				return
			}
			res, err := f(r, func(v any) error { return json.NewDecoder(io.LimitReader(r.Body, 512<<20)).Decode(v) })
			h.Set("Content-Type", "application/json")
			h.Set("Cache-Control", "no-store")
			if err != nil {
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": sentence(err.Error())})
				return
			}
			if res == nil {
				res = map[string]bool{"ok": true}
			}
			json.NewEncoder(w).Encode(res)
			return
		}
		a.serveFile(w, r, p)
	})
	return mux
}

func (a *App) serveFile(w http.ResponseWriter, r *http.Request, p string) {
	if a.serveShot(w, r, p) || a.serveIcon(w, r, p) {
		return
	}
	if n, ok := strings.CutPrefix(p, "bg/"); ok {
		w.Header().Set("Content-Type", picture(n))
		w.Header().Set("Cache-Control", "max-age=86400")
		if n == path.Base(n) && picture(n) != "" {
			if b, err := embedded.ReadFile("assets/bg/" + n); err == nil {
				w.Write(b)
				return
			}
			if safeRel("x/"+n) && a.root != "" {
				http.ServeFile(w, r, a.disk("config/txloader/forceload/mainmenu/textures/bg/"+n))
				return
			}
		}
		http.NotFound(w, r)
		return
	}
	if p == "" {
		p = "index.html"
	}
	name := "ui/" + p
	if n, ok := strings.CutPrefix(p, "art/"); ok {
		name = "assets/art/" + n
	}
	b, err := embedded.ReadFile(path.Clean(name))
	if testUI != "" {
		if x, e := os.ReadFile(filepath.Join(testUI, path.Clean(name))); e == nil {
			b, err = x, nil
		}
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch path.Ext(name) {
	case ".html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' https://cdn.modrinth.com data:; style-src 'self' 'unsafe-inline'; script-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".woff2":
		w.Header().Set("Content-Type", "font/woff2")
	case ".png":
		w.Header().Set("Content-Type", "image/png")
	}
	w.Write(b)
}

func picture(n string) string {
	switch strings.ToLower(path.Ext(n)) {
	case ".webp":
		return "image/webp"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	}
	return ""
}

// backgrounds follows the pack: new menu pictures in an update show up here too.
func (a *App) backgrounds() []string {
	set := map[string]bool{}
	l, _ := fs.ReadDir(embedded, "assets/bg")
	for _, e := range l {
		if strings.HasSuffix(e.Name(), ".webp") {
			set[e.Name()] = true
		}
	}
	if a.installed() {
		d, _ := os.ReadDir(a.disk("config/txloader/forceload/mainmenu/textures/bg"))
		own := map[string]bool{}
		for _, e := range d {
			if picture(e.Name()) != "" && safeRel("x/"+e.Name()) {
				own[e.Name()] = true
			}
		}
		if len(own) > 3 {
			set = own
		}
	}
	res := []string{}
	for n := range set {
		res = append(res, n)
	}
	sort.Strings(res)
	return res
}

func (a *App) routes(m map[string]apiFunc) {
	bg := context.Background()
	idle := func() error {
		if a.busy() {
			return errors.New("Something else is still in progress. Let it finish first.")
		}
		return nil
	}
	m["state"] = func(r *http.Request, in func(any) error) (any, error) {
		a.tmu.Lock()
		t := a.task
		a.tmu.Unlock()
		out := map[string]any{"launcher": launcherVersion, "engineName": eng.name, "totalRam": totalRAM()}
		if t != nil {
			out["task"] = t.view()
		}
		a.mu.Lock()
		root := a.root
		a.mu.Unlock()
		engine, game := false, false
		if root != "" {
			engine, game = running(root)
		}
		out["engine"], out["playing"] = engine, game
		if root != "" && !a.busy() {
			if !engine && !game {
				a.settleOpenEdits(true)
			}
			out["review"], out["borderless"], out["icons"] = a.reviewSign(), a.borderless(), a.iconStamp()
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		out["testing"], out["testAt"] = a.test, a.st.TestAt
		if a.test {
			out["testRef"], out["testName"] = a.testRef(), a.st.TestName
		}
		out["beta"] = a.onBeta()
		out["installed"], out["root"], out["version"] = a.installed() || a.test, a.root, a.st.PackVersion
		out["settings"], out["last"], out["undo"], out["low"] = a.st.Settings, a.st.Last, a.st.Undo, a.st.Low != nil
		out["note"], out["javaArgs"] = a.drop.last(), strings.Join(a.ownArgs(), " ")
		p := a.player()
		out["player"], out["playerOffline"], out["accounts"], out["crash"] = p.name, p.offline, a.shownAccounts(), a.crash
		return out, nil
	}
	m["boot"] = func(r *http.Request, in func(any) error) (any, error) {
		out := map[string]any{"backgrounds": a.backgrounds(), "drives": drives(), "linux": runtime.GOOS != "windows", "mac": runtime.GOOS == "darwin", "isNew": a.isNew}
		if b, err := embedded.ReadFile("assets/news.md"); err == nil {
			out["news"] = string(b)
		}
		go a.windowShown()
		if a.installed() { // the first look through every config file and mod takes a while on a slow disk
			go a.confGroups()
		}
		if pendingFile != "" {
			if b, err := os.ReadFile(pendingFile); err == nil && len(b) < 256<<20 {
				if s, err := openSetup(b); err == nil {
					out["setup"] = s
				}
			}
			pendingFile = ""
		}
		return out, nil
	}
	m["self/check"] = func(r *http.Request, in func(any) error) (any, error) {
		n, err := a.newLauncher(r.Context())
		return map[string]any{"new": n}, err
	}
	m["self/update"] = func(r *http.Request, in func(any) error) (any, error) {
		if root := a.now().root; root != "" && gameRunning(root) {
			return nil, errors.New("Close Minecraft first, then update the launcher.")
		}
		return nil, a.start("self", "Updating the launcher", a.updateSelf)
	}
	m["releases"] = func(r *http.Request, in func(any) error) (any, error) {
		cur := a.now()
		if cur.test && cur.version == "" { // nothing picked yet
			return map[string]any{"list": []any{}, "update": ""}, nil
		}
		if cur.test {
			n, err := a.latestTest(r.Context(), r.URL.Query().Get("force") != "")
			if err != nil {
				return nil, err
			}
			up := ""
			if n.Commit != cur.commit {
				up = n.Version
			}
			return map[string]any{"list": []any{}, "update": up}, nil
		}
		l, err := a.releases(r.Context(), r.URL.Query().Get("force") != "")
		if len(l) == 0 && err != nil {
			return nil, err
		}
		up := ""
		if n, e := a.latest(r.Context(), false); e == nil && a.installed() && n.Tag != cur.version {
			for _, x := range l { // newest first: anything above the installed one is newer
				if x.Tag == cur.version {
					break
				}
				if x.Tag == n.Tag {
					up = n.Tag
					break
				}
			}
		}
		// The next release, while it is being made, is one of the versions too.
		if b, e := a.branch(r.Context(), nextRef, r.URL.Query().Get("force") != ""); e == nil {
			b.Beta = true
			if a.onBeta() {
				up = ""
				base, _, _ := strings.Cut(cur.version, " ")
				if n, e := a.latest(r.Context(), false); e == nil && !newer(base, n.Tag) {
					up = n.Tag // it was released
				} else if b.Commit != cur.commit {
					up = b.Tag
				}
			}
			l = append([]Release{*b}, l...)
		}
		return map[string]any{"list": l, "update": up}, nil
	}
	m["folder"] = func(r *http.Request, in func(any) error) (any, error) {
		p, err := pickFolder(a, "Where should NTNH go?")
		if err != nil || p == "" { // closed without picking
			return map[string]string{"path": ""}, err
		}
		return placeFor(p)
	}
	m["install"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Drive    string          `json:"drive"`
			Folder   string          `json:"folder"` // picked by the player; empty for the usual place on the drive
			Tag      string          `json:"tag"`
			Setup    *Setup          `json:"setup"`
			Parts    map[string]bool `json:"parts"`
			Shortcut bool            `json:"shortcut"`
			RAM      int             `json:"ram"`
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		if a.installed() {
			return nil, errors.New("NTNH is already installed.")
		}
		if a.root == "" {
			root := installRoot(q.Drive)
			if q.Folder != "" {
				p, err := placeFor(q.Folder)
				if err != nil {
					return nil, err
				}
				root = p.Path
			}
			if root == "" {
				return nil, errors.New("Pick a drive to install on.")
			}
			if err := os.MkdirAll(filepath.Join(root, "launcher"), 0o755); err != nil {
				return nil, fmt.Errorf("could not create %s: %v", root, err)
			}
			set := a.st.Settings
			if err := a.load(root); err != nil {
				return nil, err
			}
			if !a.installed() {
				a.st.Settings = set
				if q.RAM >= 2048 {
					a.st.Settings.RAM = q.RAM
				}
			}
			if err := a.save(); err != nil {
				return nil, err
			}
			if err := writeJSON(filepath.Join(homeDir(), "where.json"), pointer{root}); err != nil {
				return nil, err
			}
			if a.installed() { // the picked folder held a finished install: use it, and update only when asked
				return nil, nil
			}
		}
		setup := recheck(q.Setup)
		return nil, a.start("install", "Installing NTNH", func(ctx context.Context, t *Task) (any, error) {
			t.Stage("Finding the newest NTNH", "", 0)
			rel, err := a.pickRelease(ctx, q.Tag, setup)
			if err != nil {
				return nil, err
			}
			rep, err := a.installPack(ctx, t, rel)
			if err != nil {
				return nil, err
			}
			res := map[string]any{"report": rep}
			if runtime.GOOS == "darwin" {
				settleIn(a.root, q.Shortcut) // first, because without an engine the rest is not reached
			}
			t.mu.Lock()
			t.noStop = false
			t.mu.Unlock()
			if err := a.ensureEngine(ctx, t); err != nil {
				return nil, fmt.Errorf("the pack is installed, but: %w", err)
			}
			if err := a.ensureOldJava(ctx, t); err != nil {
				return nil, fmt.Errorf("the pack is installed, but: %w", err)
			}
			if setup != nil {
				ar, err := a.applySetup(ctx, t, setup, q.Parts)
				if err != nil {
					return nil, fmt.Errorf("the pack is installed, but the shared setup could not be used: %w", err)
				}
				res["setup"] = ar
			}
			if err := a.readyModern(ctx, t); err != nil {
				logf("modern java: %v", err) // Play tries again
			}
			if err := a.prepare(); err != nil {
				return nil, err
			}
			settleIn(a.root, q.Shortcut)
			bringUninstaller(a.root)
			return res, nil
		})
	}
	m["update"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Tag      string
			NoBackup bool // the player chose to go on without
		}
		in(&q)
		if !a.installed() {
			return nil, errors.New("NTNH is not installed yet.")
		}
		return nil, a.start("update", "Updating NTNH", func(ctx context.Context, t *Task) (any, error) {
			t.Stage("Finding the version on GitHub", "", 0)
			rel, err := a.pickRelease(ctx, q.Tag, nil)
			if err != nil {
				return nil, err
			}
			if !q.NoBackup {
				if err := a.backupAll(ctx, t); err != nil {
					return nil, err
				}
			}
			rep, err := a.installPack(ctx, t, rel)
			if err == nil {
				err = a.prepare()
			}
			return map[string]any{"report": rep}, err
		})
	}
	m["testing"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ On bool }
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := idle(); err != nil {
			return nil, err
		}
		if e, g := running(a.root); e || g {
			return nil, errors.New("Close Minecraft first, then switch.")
		}
		if q.On && !a.test && !a.installed() {
			return nil, errors.New("Install NTNH first.")
		}
		return nil, a.switchCopy(q.On)
	}
	m["testing/branches"] = func(r *http.Request, in func(any) error) (any, error) {
		return a.branches(r.Context(), r.URL.Query().Get("force") != "")
	}
	m["testing/use"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ Ref string }
		if err := in(&q); err != nil {
			return nil, err
		}
		return nil, a.start("testuse", "Getting "+clip(q.Ref, 60), func(ctx context.Context, t *Task) (any, error) { return a.useBranch(ctx, t, q.Ref) })
	}
	m["testing/info"] = func(r *http.Request, in func(any) error) (any, error) { return a.testInfo(), nil }
	m["testing/copy"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ ID string }
		if err := in(&q); err != nil {
			return nil, err
		}
		return nil, a.start("worldcopy", "Copying a world", func(ctx context.Context, t *Task) (any, error) { return a.copyWorld(ctx, t, q.ID) })
	}
	m["testing/delete"] = func(r *http.Request, in func(any) error) (any, error) {
		return nil, a.start("testgone", "Deleting the testing copy", func(ctx context.Context, t *Task) (any, error) { return nil, a.dropTest(t) })
	}
	m["repair"] = func(r *http.Request, in func(any) error) (any, error) {
		if !a.installed() {
			return nil, errors.New("NTNH is not installed yet.")
		}
		return nil, a.start("repair", "Checking every pack file", func(ctx context.Context, t *Task) (any, error) {
			t.Stage("Finding the version on GitHub", "", 0)
			rel, err := a.pickRelease(ctx, a.st.PackVersion, nil)
			if err != nil {
				return nil, err
			}
			rep, err := a.installPack(ctx, t, rel)
			return map[string]any{"report": rep}, err
		})
	}
	m["undo"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ NoBackup bool }
		in(&q)
		return nil, a.start("undo", "Undoing the last change", func(ctx context.Context, t *Task) (any, error) {
			if !q.NoBackup && a.undoVersion() != a.now().version {
				if err := a.backupAll(ctx, t); err != nil {
					return nil, err
				}
			}
			t.mu.Lock()
			t.noStop = true
			t.mu.Unlock()
			t.Stage("Putting the previous files back", "", 0)
			return nil, a.undo()
		})
	}
	m["game/end"] = func(r *http.Request, in func(any) error) (any, error) {
		if a.root != "" {
			a.ended.Store(true)
			endGame(a.root)
		}
		return nil, nil
	}
	m["stop"] = func(r *http.Request, in func(any) error) (any, error) {
		a.tmu.Lock()
		defer a.tmu.Unlock()
		if a.task != nil && !a.task.finished() && a.task.view().CanTop {
			a.task.cancel()
		}
		return nil, nil
	}
	m["mods"] = func(r *http.Request, in func(any) error) (any, error) {
		if !a.installed() {
			return map[string]any{"mods": []any{}}, nil
		}
		l := a.listMods()
		a.upd.mu.Lock()
		defer a.upd.mu.Unlock()
		return map[string]any{"mods": l, "checked": a.upd.At, "failed": a.upd.Failed}, nil
	}
	m["mod/set"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Path string
			On   bool
			Also []string
			Sure bool
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := idle(); err != nil {
			return nil, err
		}
		if gameRunning(a.root) {
			return nil, errors.New("Close Minecraft first. Mods can only change while it is off.")
		}
		if !q.Sure {
			if rel := related(a.listMods(), q.Path, q.On); len(rel) > 0 {
				return map[string]any{"ask": rel}, nil
			}
		}
		for _, p := range append([]string{q.Path}, q.Also...) {
			if err := a.setMod(p, q.On); err != nil {
				return nil, err
			}
			if isModern(p) {
				a.setModern(q.On)
			}
		}
		return nil, nil
	}
	modTask := func(kind, title string, f func(ctx context.Context, t *Task, p string) (any, error)) apiFunc {
		return func(r *http.Request, in func(any) error) (any, error) {
			var q struct{ Path string }
			in(&q)
			if kind != "add" && kind != "modcheck" && (!isMod(q.Path) || !safeRel(q.Path)) {
				return nil, errors.New("Unknown mod.")
			}
			return nil, a.start(kind, title, func(ctx context.Context, t *Task) (any, error) { return f(ctx, t, q.Path) })
		}
	}
	m["mod/check"] = modTask("modcheck", "Checking for newer mods", func(ctx context.Context, t *Task, p string) (any, error) { return a.checkModUpdates(ctx, t) })
	m["mod/update"] = modTask("modupdate", "Updating a mod", a.updateMod)
	m["mod/revert"] = modTask("modrevert", "Going back to the pack version", a.packVersion)
	m["mod/remove"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ Path string }
		in(&q)
		if err := idle(); err != nil {
			return nil, err
		}
		return nil, a.deleteMod(q.Path)
	}
	m["mod/file"] = func(r *http.Request, in func(any) error) (any, error) {
		if err := idle(); err != nil {
			return nil, err
		}
		n, err := a.addFile(r.URL.Query().Get("name"), io.LimitReader(r.Body, 1<<30))
		return map[string]string{"name": n}, err
	}
	m["mod/site"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ Path string }
		in(&q)
		u := sites[q.Path]
		if u == "" {
			return nil, errors.New("Unknown site.")
		}
		if !a.siteWindow(u) {
			openPath(u) // no window of our own on this PC: the browser does
			a.watchDownloads(q.Path)
		}
		return nil, nil
	}
	for _, k := range []string{"mod/set", "mod/update", "mod/revert", "mod/remove", "mod/file", "mod/site"} {
		f := m[k]
		m[k] = func(r *http.Request, in func(any) error) (any, error) {
			if a.test { // every tester has the same mods
				return nil, errors.New("You cannot change the status of your mods when on a testing version.")
			}
			return f(r, in)
		}
	}
	m["places"] = func(r *http.Request, in func(any) error) (any, error) {
		return map[string]any{"worlds": a.worlds(), "servers": a.servers()}, nil
	}
	m["server/add"] = func(r *http.Request, in func(any) error) (any, error) {
		var s Server
		if err := in(&s); err != nil {
			return nil, err
		}
		ad, err := cleanAddr(s.Addr)
		if err != nil {
			return nil, err
		}
		s.Addr, s.Name = ad, clip(strings.TrimSpace(s.Name), 60)
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, x := range a.st.Servers {
			if strings.EqualFold(x.Addr, s.Addr) {
				return nil, errors.New("That server is already in your list.")
			}
		}
		a.st.Servers = append(a.st.Servers, s)
		return nil, a.save()
	}
	m["server/remove"] = func(r *http.Request, in func(any) error) (any, error) {
		var s Server
		in(&s)
		a.mu.Lock()
		defer a.mu.Unlock()
		var l []Server
		for _, x := range a.st.Servers {
			if x.Addr != s.Addr {
				l = append(l, x)
			}
		}
		a.st.Servers = l
		if j := a.st.Last; j != nil && j.Kind == "server" && strings.EqualFold(j.ID, s.Addr) { // nothing to rejoin
			a.st.Last = nil
		}
		return nil, a.save()
	}
	m["play"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ Join *Joined }
		in(&q)
		if e, g := running(a.root); g {
			return nil, errors.New("Minecraft is already running.")
		} else if e && q.Join == nil {
			return nil, errors.New("The game is already starting. If a sign-in window is open, finish it there.")
		}
		return nil, a.start("play", "Starting NTNH", func(ctx context.Context, t *Task) (any, error) { return a.play(ctx, t, q.Join) })
	}
	m["accounts"] = func(r *http.Request, in func(any) error) (any, error) {
		return nil, a.start("accounts", "Sign in", func(ctx context.Context, t *Task) (any, error) { return a.accounts(ctx, t) })
	}
	m["account/add"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ Name string }
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := idle(); err != nil {
			return nil, err
		}
		if a.root != "" {
			if e, _ := running(a.root); e {
				return nil, errPrismOpen
			}
		}
		if err := a.addOfflineAccount(q.Name); err != nil {
			return nil, err
		}
		return map[string]string{"name": strings.TrimSpace(q.Name)}, nil
	}
	m["account/remove"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ Name string }
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := idle(); err != nil {
			return nil, err
		}
		if a.root != "" {
			if e, _ := running(a.root); e {
				return nil, errPrismOpen
			}
		}
		name := strings.TrimSpace(q.Name)
		a.mu.Lock()
		defer a.mu.Unlock()
		p := a.player()
		if err := a.removeOfflineAccount(name); err != nil {
			return nil, err
		}
		if a.st.Settings.Account == name && p.offline {
			a.st.Settings.Account, a.st.Settings.AccountOffline = "", false
			return nil, a.save()
		}
		return nil, nil
	}
	m["settings"] = func(r *http.Request, in func(any) error) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		s := a.st.Settings
		if err := in(&s); err != nil {
			return nil, err
		}
		s.RAM = min(max(s.RAM, 2048), 65536)
		s.SlideSeconds = min(max(s.SlideSeconds, 5), 600)
		if strings.ContainsAny(s.ExtraJavaArgs, "\r\n") {
			return nil, errors.New("Java arguments must be on one line.")
		}
		o := a.st.Settings
		s.ModernJava, s.ModernPath, s.JavaPath = o.ModernJava, o.ModernPath, o.JavaPath // "java" checks these
		a.st.Settings = s
		return nil, a.save()
	}
	// Version picks a Java to download for LWJGL3ify. Path is the player's own Java, empty for the launcher's.
	m["java"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Modern, Pick  bool
			Version, Path string
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		if q.Version == "8" || q.Version != "" && javaBuilds[q.Version].url == "" {
			return nil, errors.New("Unknown Java version.")
		}
		if q.Pick {
			p, err := pickFolder(a, "Where is Java installed?")
			if err != nil {
				logf("java folder: %v", err)
				return nil, errors.New("The folder window could not be opened. Paste the path instead.")
			}
			if p == "" { // closed without picking
				return nil, nil
			}
			q.Path = p
		}
		if q.Path = strings.TrimSpace(q.Path); q.Path != "" {
			p, err := pickJava(q.Path, q.Modern)
			if err != nil {
				return nil, err
			}
			q.Path = p
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		s := &a.st.Settings
		switch {
		case q.Version != "":
			s.ModernJava, s.ModernPath = q.Version, ""
		case q.Modern:
			s.ModernPath = q.Path
		default:
			s.JavaPath = q.Path
		}
		return nil, a.save()
	}
	m["share/make"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Name  string
			Parts map[string]bool
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		return a.makeSetup(r.Context(), q.Name, q.Parts)
	}
	m["share/save"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ Name, Code string }
		if err := in(&q); err != nil {
			return nil, err
		}
		s, err := openSetup([]byte(q.Code))
		if err != nil {
			return nil, err
		}
		b, err := packSetup(s)
		if err != nil {
			return nil, err
		}
		n := "NTNH setup"
		if x := strings.Trim(safeName(q.Name), "_."); x != "" {
			n += " from " + x
		}
		p := filepath.Join(downloads(), n+".ntnh")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return nil, err
		}
		reveal(p)
		return map[string]string{"path": p}, nil
	}
	m["share/server"] = func(r *http.Request, in func(any) error) (any, error) {
		if err := idle(); err != nil {
			return nil, err
		}
		c, err := a.serverZip(filepath.Join(downloads(), "NTNH config for server.zip"))
		if err == nil {
			reveal(c.Path)
		}
		return c, err
	}
	m["borderless"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ On bool }
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := idle(); err != nil {
			return nil, err
		}
		return nil, a.setBorderless(q.On)
	}
	m["share/open"] = func(r *http.Request, in func(any) error) (any, error) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 256<<20))
		if err != nil {
			return nil, err
		}
		return openSetup(b)
	}
	m["share/apply"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Setup *Setup
			Parts map[string]bool
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		s := recheck(q.Setup)
		if s == nil {
			return nil, errSetup
		}
		return nil, a.start("setup", "Using the shared setup", func(ctx context.Context, t *Task) (any, error) {
			if a.test && q.Parts != nil {
				q.Parts["mods"] = false
			}
			return a.applySetup(ctx, t, s, q.Parts)
		})
	}
	m["others"] = func(r *http.Request, in func(any) error) (any, error) {
		if p := r.URL.Query().Get("path"); p != "" {
			if o := otherAt(strings.Trim(strings.TrimSpace(p), `"`)); o != nil {
				return []*Other{o}, nil
			}
			return nil, errors.New("There is no NTNH in that folder. Pick the folder that has mods and config inside.")
		}
		return a.others(), nil
	}
	m["bring"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Path  string
			Parts map[string]bool
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		return nil, a.start("bring", "Bringing over your NTNH", func(ctx context.Context, t *Task) (any, error) {
			return a.bringOver(ctx, t, q.Path, q.Parts)
		})
	}
	m["licenses"] = func(r *http.Request, in func(any) error) (any, error) {
		b, err := embedded.ReadFile("assets/licenses.txt")
		return map[string]string{"text": string(b)}, err
	}
	m["quit"] = func(r *http.Request, in func(any) error) (any, error) {
		time.AfterFunc(150*time.Millisecond, a.win.close)
		return nil, nil
	}
	m["open"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ What, URL string }
		in(&q)
		switch q.What {
		case "game":
			openPath(a.game())
		case "mods", "saves", "shaderpacks", "resourcepacks", "screenshots", "crash-reports", "config":
			os.MkdirAll(a.disk(q.What), 0o755)
			openPath(a.disk(q.What))
		case "log":
			reveal(logPath)
		case "file": // shows one config file in its folder
			if !confPath(q.URL) || !exists(a.disk(q.URL)) {
				return nil, errors.New("That file is not there any more.")
			}
			reveal(a.disk(q.URL))
		case "url":
			for _, h := range []string{"https://github.com/", "https://modrinth.com/", "https://www.curseforge.com/", "https://discord.gg/wtNVzeE5QB", "https://ntnewhorizons.com/", "https://prismlauncher.org/", "https://www.minecraft.net/"} {
				if strings.HasPrefix(q.URL, h) {
					openPath(q.URL)
					return nil, nil
				}
			}
			return nil, errors.New("That address is not on the launcher's list.")
		}
		return nil, nil
	}
	confAPI(a, m, idle)
	a.backupRoutes(m)
	a.crashRoutes(m)
	a.shotRoutes(m)
	m["lowend"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ On bool }
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := idle(); err != nil {
			return nil, err
		}
		if !a.installed() {
			return nil, errors.New("NTNH is not installed yet.")
		}
		return nil, a.setLowEnd(q.On)
	}
	_ = bg
}

// recheck passes a setup that went through the window back through the same checks as a file.
func recheck(s *Setup) *Setup {
	if s == nil {
		return nil
	}
	b, err := packSetup(s)
	if err != nil {
		return nil
	}
	s, err = openSetup(b)
	if err != nil {
		return nil
	}
	return s
}

func (a *App) pickRelease(ctx context.Context, tag string, s *Setup) (*Release, error) {
	if a.test {
		return a.latestTest(ctx, false)
	}
	if tag == nextRef || tag != "" && a.onBeta() && tag == a.now().version {
		return a.branch(ctx, nextRef, false)
	}
	l, err := a.releases(ctx, false)
	if tag == "" && s != nil {
		tag = s.Pack // the same version as the friend, so shared servers fit
		found := false
		for _, r := range l {
			found = found || r.Tag == tag
		}
		if !found {
			tag = ""
		}
	}
	if tag != "" {
		for i := range l {
			if l[i].Tag == tag || l[i].Version == tag {
				return &l[i], nil
			}
		}
		if err == nil {
			err = errors.New("version " + tag + " is not on GitHub any more")
		}
		return nil, err
	}
	return a.latest(ctx, false)
}
