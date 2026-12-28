package main

import (
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const launcherVersion = "2.2"

type Settings struct {
	RAM             int    `json:"ram"` // MB
	KeepDisabled    bool   `json:"keepDisabled"`
	KeepConfig      bool   `json:"keepConfig"`
	DropAdded       bool   `json:"dropAdded"` // an update switches off mods that are not part of the pack
	CheckUpdates    bool   `json:"checkUpdates"`
	Prereleases     bool   `json:"prereleases"`
	OnLaunch        string `json:"onLaunch"` // minimize, stay, close
	SlideSeconds    int    `json:"slideSeconds"`
	Still           bool   `json:"still"` // no slow camera movement on the background
	ExtraJavaArgs   string `json:"extraJavaArgs"`
	Account         string `json:"account,omitempty"`        // which signed-in player to use
	AccountOffline  bool   `json:"accountOffline,omitempty"` // the picked one is the offline account of that name
	Testing         bool   `json:"testing,omitempty"`        // use the separate copy for test versions
	NoBackup        bool   `json:"noBackup,omitempty"`       // do not back up worlds before the pack changes
	Modern          *bool  `json:"modern,omitempty"`         // unset means yes
	ModernJava      string `json:"modernJava,omitempty"`     // which Java to download for LWJGL3ify; unset means the newest
	ModernPath      string `json:"modernPath,omitempty"`     // the player's own Java for LWJGL3ify, instead of a downloaded one
	JavaPath        string `json:"javaPath,omitempty"`       // the player's own Java 8
	DisclaimerShown bool   `json:"-"`
}

type Source struct {
	Path     string `json:"path"`
	Source   string `json:"source"`
	URL      string `json:"url,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Side     string `json:"side,omitempty"`
	Metafile string `json:"metafile,omitempty"`
	Project  string `json:"project,omitempty"`
	ModID    string `json:"mod-id,omitempty"`
	Version  string `json:"version,omitempty"`
	CFProj   int    `json:"project-id,omitempty"`
	CFFile   int    `json:"file-id,omitempty"`
	Hold     any    `json:"hold,omitempty"`
}

// Slug is stable across versions of the pack, unlike the file name.
func (s *Source) Slug() string {
	if s.Metafile != "" {
		return strings.TrimSuffix(strings.TrimPrefix(s.Metafile, "mods/"), ".pw.toml")
	}
	return stem(s.Path)
}

// Override is a pack mod the player moved to another version.
type Override struct {
	Path   string `json:"path"`   // where the replacement lives, without .disabled
	PackAt string `json:"packAt"` // the pack's own path
	CRC    uint32 `json:"crc"`    // the pack file it replaced
	Source Source `json:"source"`
	Label  string `json:"label"`
}

type FileSum struct {
	CRC  uint32 `json:"c"`
	Size int64  `json:"s"`
}

type Server struct {
	Name string `json:"name"`
	Addr string `json:"addr"`
}

type Joined struct {
	Kind string    `json:"kind"` // world or server
	ID   string    `json:"id"`
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

type State struct {
	PackVersion string               `json:"packVersion"`
	Commit      string               `json:"commit,omitempty"` // of a test version
	TestAt      time.Time            `json:"testAt"`
	TestRef     string               `json:"testRef,omitempty"`    // the branch in the testing copy
	TestName    string               `json:"testName,omitempty"`   // and what it calls itself
	WorldsSeen  bool                 `json:"worldsSeen,omitempty"` // worlds from before 1.9.2 were looked at once
	WorldsOf    string               `json:"worldsOf,omitempty"`   // the branch whose worlds are in the saves folder
	InstalledAt time.Time            `json:"installedAt"`
	Settings    Settings             `json:"settings"`
	Sources     map[string]*Source   `json:"sources"` // slug -> pack mod
	Overrides   map[string]*Override `json:"overrides"`
	Added       map[string]*Source   `json:"added"` // path -> where an added mod came from
	Servers     []Server             `json:"servers"`
	Last        *Joined              `json:"last"`
	Undo        *UndoInfo            `json:"undo"`
	Shortcut    bool                 `json:"shortcut"`
	CalmLoading string               `json:"calmLoading,omitempty"` // pack version whose loading screen was set for modern Java
	IconOff     bool                 `json:"iconOff,omitempty"`     // the window icon was switched off for modern Java
	Low         *LowEnd              `json:"low,omitempty"`         // set while Low-end PC mode is on
	Lists       []string             `json:"lists,omitempty"`       // list settings the player changed: "file\nkey"
}

type UndoInfo struct {
	Label string    `json:"label"`
	At    time.Time `json:"at"`
}

type App struct {
	mu    sync.Mutex // guards st and manifest
	root  string     // the install folder; empty until chosen
	st    State
	main  State              // the regular copy, while the testing copy is in use
	test  bool               // the testing copy is in use
	files map[string]FileSum // every file the installed pack version shipped
	task  *Task
	tmu   sync.Mutex
	accMu sync.Mutex // held from reading accounts.json to writing it back
	mods  modCache
	upd   updateCache
	rel   releaseCache
	tests testCache
	ping  pingCache
	win   window
	site  site
	drop  dropped
	asked atomic.Int64 // when the page last asked for something
	told  atomic.Pointer[facts]
	ended atomic.Bool // the launcher ended the game itself
	self  selfCache
	isNew bool // the first start of this version of the launcher
	shown sync.Once
	crash map[string]any // the last game that ended without closing normally
}

func defaultSettings() Settings {
	ram := 6144
	if t := totalRAM(); t > 0 {
		switch {
		case t < 7000:
			ram = 3072
		case t < 10000:
			ram = 4096
		case t < 15000:
			ram = 5120
		case t >= 30000:
			ram = 8192
		}
	}
	return Settings{RAM: ram, KeepDisabled: true, KeepConfig: true, CheckUpdates: true, OnLaunch: "minimize", SlideSeconds: 20}
}

// instance is the folder of the copy in use. The testing copy has its own game folder and its own bookkeeping, and
// shares the program, Java, the account and Minecraft's own files with the regular one.
func (a *App) instance() string { return instanceName(a.test) }
func instanceName(test bool) string {
	if test {
		return "NTNH-Testing"
	}
	return "NTNH"
}
func (a *App) gameOf(test bool) string {
	return filepath.Join(a.root, "instances", instanceName(test), ".minecraft")
}
func (a *App) game() string { return a.gameOf(a.test) }
func (a *App) ownOf(test bool, p ...string) string {
	base := []string{a.root, "launcher"}
	if test {
		base = append(base, "testing")
	}
	return filepath.Join(append(base, p...)...)
}
func (a *App) own(p ...string) string { return a.ownOf(a.test, p...) }
func (a *App) installed() bool        { n := a.now(); return n.root != "" && n.version != "" }

// facts is what the window asks about while a task may be changing it.
type facts struct {
	root, version, commit, ref string
	test                       bool
}

// now gives the facts as they were last written down.
func (a *App) now() facts {
	if p := a.told.Load(); p != nil {
		return *p
	}
	return facts{}
}

// tell renews the facts; the caller holds mu.
func (a *App) tell() {
	a.told.Store(&facts{a.root, a.st.PackVersion, a.st.Commit, a.st.TestRef, a.test})
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o644); err != nil {
		return err
	}
	return replaceFile(path+".tmp", path)
}

// replaceFile renames over an existing file, waiting out virus scanners that briefly hold it.
func replaceFile(from, to string) error {
	var err error
	for i := 0; i < 12; i++ {
		if err = os.Rename(from, to); err == nil || errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(time.Duration(20+i*40) * time.Millisecond)
	}
	return err
}

func moveFile(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if err := replaceFile(from, to); err != nil {
		if errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "being used") {
			return errors.New(filepath.Base(from) + " is in use. Close Minecraft first, then try again.")
		}
		return err
	}
	return nil
}

func (a *App) load(root string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.root, a.test = root, false
	if err := a.loadCopy(); err != nil {
		return err
	}
	if a.st.Settings.Testing {
		if err := a.useCopy(true); err != nil {
			logf("testing copy: %v", err)
			return a.useCopy(false)
		}
	}
	return nil
}

// useCopy changes between the regular and the testing copy. Settings are the same for both. The caller holds mu.
func (a *App) useCopy(test bool) error {
	if test == a.test {
		return nil
	}
	set := a.st.Settings
	set.Testing = test
	if test {
		a.main = a.st
	}
	a.test = test
	err := a.loadCopy()
	a.st.Settings = set
	a.main.Settings = set
	a.mods.forget()
	a.upd.mu.Lock()
	a.upd.At, a.upd.ByPath = time.Time{}, nil
	a.upd.mu.Unlock()
	return err
}

func (a *App) loadCopy() error {
	a.st = State{}
	a.files = map[string]FileSum{}
	err := readJSON(a.own("state.json"), &a.st)
	lists.Lock()
	lists.m = map[string]bool{}
	for _, x := range a.st.Lists {
		lists.m[x] = true
	}
	lists.Unlock()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err != nil {
		a.st.Settings = defaultSettings()
	}
	if err := readJSON(a.own("files.json"), &a.files); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if a.st.Sources == nil {
		a.st.Sources = map[string]*Source{}
	}
	if a.st.Overrides == nil {
		a.st.Overrides = map[string]*Override{}
	}
	if a.st.Added == nil {
		a.st.Added = map[string]*Source{}
	}
	err = a.recover()
	a.tell()
	a.keepChoice()
	return err
}

// save writes the state; the caller holds mu.
func (a *App) save() error {
	a.tell()
	if a.root == "" {
		return nil
	}
	if a.test {
		a.main.Settings = a.st.Settings
		if err := writeJSON(a.ownOf(false, "state.json"), &a.main); err != nil {
			return err
		}
	}
	return writeJSON(a.own("state.json"), &a.st)
}

func fileSum(path string) (FileSum, error) {
	f, err := os.Open(path)
	if err != nil {
		return FileSum{}, err
	}
	defer f.Close()
	h := crc32.NewIEEE()
	n, err := io.Copy(h, f)
	return FileSum{h.Sum32(), n}, err
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func copyFile(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	i, err := os.Open(from)
	if err != nil {
		return err
	}
	defer i.Close()
	o, err := os.Create(to + ".part")
	if err != nil {
		return err
	}
	_, err = io.Copy(o, i)
	if e := o.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if s, e := os.Stat(from); e == nil {
		os.Chtimes(to+".part", s.ModTime(), s.ModTime())
	}
	return replaceFile(to+".part", to)
}
