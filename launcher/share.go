package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// A Setup is what one player hands to another: which mods are on, tweaks and settings.
// It holds no mod files, only where to get them, and nothing about accounts.
type Setup struct {
	Format  int        `json:"format"`
	Name    string     `json:"name"`
	Pack    string     `json:"pack"`
	Made    time.Time  `json:"made"`
	Mods    *ModSet    `json:"mods,omitempty"`
	Config  []ConfFile `json:"config,omitempty"`
	Graph   *Graphics  `json:"graphics,omitempty"`
	Keys    KV         `json:"controls"`
	Sound   KV         `json:"sound"`
	RAM     int        `json:"ram,omitempty"`
	Servers []Server   `json:"servers,omitempty"`
	Packs   []string   `json:"resourcePacks,omitempty"`
	Diff    bool       `json:"diff,omitempty"` // game settings that match the pack's defaults are left out
}

type KV map[string]string

type ModSet struct {
	Off     []string            `json:"off"`
	Changed map[string]Override `json:"changed,omitempty"`
	Added   []*Source           `json:"added,omitempty"`
	AddOff  []string            `json:"addedOff,omitempty"`
	Unknown []string            `json:"unknown,omitempty"`
}

type ConfFile struct {
	Path string `json:"path"`
	Set  KV     `json:"set,omitempty"`
	Data []byte `json:"data,omitempty"`
}

type Graphics struct {
	Options KV         `json:"options,omitempty"`
	Files   []ConfFile `json:"files,omitempty"`
	Shader  string     `json:"shader,omitempty"`
}

var videoKeys = regexp.MustCompile(`^(fov|gamma|saturation|renderDistance|guiScale|particles|bobView|anaglyph3d|advancedOpengl|maxFps|fboEnable|difficulty__|fancyGraphics|ao|clouds|renderClouds|enableVsync|fullscreen|mipmapLevels|anisotropicFiltering|performanceToEnable|chunkUpdates|of[A-Z]\w*)$`)
var keyKeys = regexp.MustCompile(`^(key_.+|invertYMouse|mouseSensitivity|touchscreen)$`)
var soundKeys = regexp.MustCompile(`^soundCategory_.+$`)

var graphicsFiles = []string{"optionsnf.txt", "config/angelica-options.json", "config/shaders.properties", "config/angelica-modules.cfg", "config/angelica.cfg"}

// Files that only make sense on one computer, or that belong to the private build.
var ownFiles = regexp.MustCompile(`(?i)^(config/(lwjgl3ify.*|itlt\.cfg|craftpresence\.json|identity|splash\.properties|oauth.*|openfm/.*|xaeropatreon\.txt|angelica-debug.*|fastcraft\.ini|localconfig.*|usercache.*|catalogue_favourites\.txt|minemoticon/.*|JustEnoughCalculation/.*|HardcoreEnderExpansion\.clientsave\.cfg))$`)
var secretRe = regexp.MustCompile(`(?im)(?:password|passwd|token|secret|api[_-]?key|webhook)[\w"' ]{0,20}[=:]\s*"?([A-Za-z0-9+/_\-.:]{12,})`)

func looksSecret(b []byte) bool {
	for _, m := range secretRe.FindAllSubmatch(b, -1) {
		v := strings.ToLower(string(m[1]))
		if v != "" && regexp.MustCompile(`\d`).MatchString(v) && !strings.Contains(v, ":") {
			return true
		}
	}
	return false
}

// defaults are the game settings a fresh copy of the pack starts with.
func (a *App) defaults() KV {
	m := KV{}
	for _, f := range []string{"config/defaultoptions.txt", "config/defaultkeys.txt"} {
		b, err := a.pristine(f)
		if err != nil {
			b, _ = os.ReadFile(a.disk(f))
		}
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimRight(l, "\r")
			i := strings.Index(l, ":")
			if strings.HasPrefix(l, "key_") {
				if j := keyEnd.FindStringIndex(l); j != nil {
					i = j[0] // key names may hold a colon, and so may the value (41:SHIFT)
				}
			}
			if i > 0 {
				m[l[:i]] = l[i+1:]
			}
		}
	}
	return m
}

var keyEnd = regexp.MustCompile(`:-?\d+(:[A-Z]*)?$`)

func readOptions(b []byte) KV {
	m := KV{}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimRight(l, "\r")
		k, v, ok := strings.Cut(l, ":")
		if j := keyEnd.FindStringIndex(l); j != nil && strings.HasPrefix(l, "key_") {
			k, v = l[:j[0]], l[j[0]+1:]
		}
		if ok && k != "" {
			m[k] = v
		}
	}
	return m
}

func writeOptions(b []byte, set KV) []byte {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n"), "\n")
	left := KV{}
	for k, v := range set {
		left[k] = v
	}
	for i, l := range lines {
		k, _, ok := strings.Cut(l, ":")
		if j := keyEnd.FindStringIndex(l); j != nil && strings.HasPrefix(l, "key_") {
			k = l[:j[0]]
		}
		if ok {
			if v, ok := left[k]; ok {
				lines[i] = k + ":" + v
				delete(left, k)
			}
		}
	}
	var ks []string
	for k := range left {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	for _, k := range ks {
		lines = append(lines, k+":"+left[k])
	}
	return []byte(strings.TrimLeft(strings.Join(lines, "\n"), "\n") + "\n")
}

func pick(o KV, re *regexp.Regexp) KV {
	m := KV{}
	for k, v := range o {
		if re.MatchString(k) {
			m[k] = v
		}
	}
	return m
}

// configDiff lists the player's own changes to files the pack ships.
func (a *App) configDiff(game string) (out []ConfFile, hidden []string) {
	root := a.own("pristine")
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		r, _ := filepath.Rel(root, p)
		rel := filepath.ToSlash(r)
		if ownFiles.MatchString(rel) || contains(graphicsFiles, rel) || !strings.HasPrefix(rel, "config/") && !strings.HasPrefix(rel, "scripts/") {
			return nil
		}
		base, e1 := os.ReadFile(p)
		mine, e2 := os.ReadFile(filepath.Join(game, r))
		if e1 != nil || e2 != nil || len(mine) > 512<<10 || sameConfig(rel, base, mine) {
			return nil
		}
		c, ok := diffFile(rel, base, mine)
		if !ok {
			return nil
		}
		if looksSecret(mine) && (c.Data != nil || looksSecret([]byte(fmt.Sprint(c.Set)))) {
			hidden = append(hidden, rel)
			return nil
		}
		out = append(out, c)
		return nil
	})
	// HBM's example files that the player switched on
	for _, dir := range []string{"config/hbmConfig", "config/hbmRecipes"} {
		l, _ := os.ReadDir(filepath.Join(game, filepath.FromSlash(dir)))
		for _, e := range l {
			rel := dir + "/" + e.Name()
			if e.IsDir() || !strings.HasPrefix(e.Name(), "hbm") || !strings.HasSuffix(e.Name(), ".json") || exists(a.pristinePath(rel)) || !exists(filepath.Join(game, dir, "_"+e.Name())) {
				continue
			}
			if b, err := os.ReadFile(filepath.Join(game, dir, e.Name())); err == nil && len(b) <= 512<<10 && utf8.Valid(b) {
				out = append(out, ConfFile{Path: rel, Data: b})
			}
		}
	}
	return
}

func diffFile(rel string, base, mine []byte) (ConfFile, bool) {
	c := ConfFile{Path: rel}
	if keyed(rel) {
		if c.Set = changedKeys(rel, base, mine); len(c.Set) == 0 {
			return c, false // only rewritten by the game, or lists the game manages itself
		}
		return c, true
	}
	if !utf8.Valid(mine) {
		return c, false
	}
	c.Data = mine
	return c, true
}

type sharePreview struct {
	Setup   *Setup   `json:"setup"`
	Code    string   `json:"code"`
	Left    []string `json:"left"`    // mods that cannot be shared automatically
	Private []string `json:"private"` // the private build, never shared
	Hidden  []string `json:"hidden"`  // config files that may hold a password
	Home    []string `json:"home"`    // server addresses that only work on the same network
}

// makeSetup collects the chosen parts.
func (a *App) makeSetup(ctx context.Context, name string, parts map[string]bool) (*sharePreview, error) {
	pr := &sharePreview{Left: []string{}, Private: []string{}, Hidden: []string{}, Home: []string{}}
	s := &Setup{Format: 1, Name: clip(strings.TrimSpace(name), 40), Pack: a.now().version, Made: time.Now().UTC().Truncate(time.Second)}
	pr.Setup = s
	if parts["mods"] {
		s.Mods = &ModSet{Off: []string{}, Changed: map[string]Override{}}
		list := a.listMods()
		var ask []*Mod
		seen := map[string]bool{}
		a.mu.Lock()
		for _, m := range list {
			if m.Slug != "" {
				seen[m.Slug] = true
				if !m.On {
					s.Mods.Off = append(s.Mods.Off, m.Slug)
				}
				if o := a.st.Overrides[m.Slug]; o != nil && o.Source.URL != "" {
					s.Mods.Changed[m.Slug] = *o
				}
				continue
			}
			if m.Kind == "launcher" {
				continue // every launcher brings its own
			}
			if m.Private {
				if m.On {
					pr.Private = append(pr.Private, m.Name)
				}
				continue
			}
			if src := a.st.Added[m.Path]; src != nil && hostAllowed(src.URL) {
				c := *src
				c.Path = m.Path
				s.Mods.Added = append(s.Mods.Added, &c)
				if !m.On {
					s.Mods.AddOff = append(s.Mods.AddOff, m.Path)
				}
				continue
			}
			if m.On {
				ask = append(ask, m)
			}
		}
		for slug := range a.st.Sources {
			if !seen[slug] {
				s.Mods.Off = append(s.Mods.Off, slug)
			}
		}
		a.mu.Unlock()
		sort.Strings(s.Mods.Off)
		// Mods dropped in by hand can often be recognised on Modrinth by their fingerprint.
		for _, m := range ask {
			if src := lookupHash(ctx, a.disk(m.Path)); src != nil {
				src.Path = m.Path
				s.Mods.Added = append(s.Mods.Added, src)
				a.mu.Lock()
				a.st.Added[m.Path] = src
				a.save()
				a.mu.Unlock()
				continue
			}
			s.Mods.Unknown = append(s.Mods.Unknown, m.Name)
			pr.Left = append(pr.Left, m.Name)
		}
	}
	if parts["config"] {
		s.Config, pr.Hidden = a.configDiff(a.game())
		if pr.Hidden == nil {
			pr.Hidden = []string{}
		}
	}
	ob, _ := os.ReadFile(a.disk("options.txt"))
	all := readOptions(ob)
	opt := KV{}
	def := a.defaults()
	s.Diff = len(def) > 0
	hush := a.privateIDs()
	for k, v := range all {
		if d, ok := def[k]; (!ok || !sameValue(d, v)) && !mentions(k, hush) {
			opt[k] = v
		}
	}
	if parts["graphics"] {
		g := &Graphics{Options: pick(opt, videoKeys)}
		for _, p := range graphicsFiles {
			mine, err := os.ReadFile(a.disk(p))
			if err != nil {
				continue
			}
			if base, err := a.pristine(p); err == nil {
				if sameConfig(p, base, mine) {
					continue
				}
				if c, ok := diffFile(p, base, mine); ok {
					g.Files = append(g.Files, c)
				}
			} else if utf8.Valid(mine) && len(mine) < 64<<10 {
				g.Files = append(g.Files, ConfFile{Path: p, Data: mine})
			}
		}
		if b, err := os.ReadFile(a.disk("config/shaders.properties")); err == nil {
			g.Shader = strings.TrimSpace(readKeys("x.properties", b)["shaderPack"])
			if strings.HasPrefix(g.Shader, "(") {
				g.Shader = ""
			}
		}
		if g.Shader != "" && safeRel("shaderpacks/"+g.Shader) {
			p := "shaderpacks/" + g.Shader + ".txt"
			if b, err := os.ReadFile(a.disk(p)); err == nil && utf8.Valid(b) && len(b) < 64<<10 {
				g.Files = append(g.Files, ConfFile{Path: p, Data: b})
			}
		}
		s.Graph = g
	}
	if parts["controls"] {
		s.Keys = pick(opt, keyKeys)
	}
	if parts["sound"] {
		s.Sound = pick(opt, soundKeys)
	}
	if parts["resourcePacks"] {
		var l []string
		json.Unmarshal([]byte(all["resourcePacks"]), &l)
		s.Packs = []string{}
		for _, p := range l {
			if safeRel("resourcepacks/"+p) && exists(a.disk("resourcepacks/"+p)) {
				s.Packs = append(s.Packs, p)
			}
		}
	}
	if parts["memory"] {
		s.RAM = a.st.Settings.RAM
	}
	if parts["servers"] {
		for _, v := range a.servers() {
			if v.Kind != "official" {
				s.Servers = append(s.Servers, v.Server)
				h, _, _ := strings.Cut(v.Addr, ":")
				if ip := net.ParseIP(h); h == "localhost" || ip != nil && (ip.IsPrivate() || ip.IsLoopback()) {
					pr.Home = append(pr.Home, v.Addr)
				}
			}
		}
	}
	b, err := packSetup(s)
	if err != nil {
		return nil, err
	}
	pr.Code = "NTNH1:" + base64.RawURLEncoding.EncodeToString(b)
	return pr, nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func lookupHash(ctx context.Context, p string) *Source {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	h := sha1File(p)
	var v mrVersion
	if h == "" || getJSON(ctx, "https://api.modrinth.com/v2/version_file/"+h+"?algorithm=sha1", &v) != nil {
		return nil
	}
	for _, f := range v.Files {
		if strings.EqualFold(f.Hashes.SHA1, h) && hostAllowed(f.URL) {
			return &Source{Source: "modrinth", URL: f.URL, ModID: v.Project, Version: v.ID}
		}
	}
	return nil
}

func packSetup(s *Setup) ([]byte, error) {
	j, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	g, _ := gzip.NewWriterLevel(&b, 9)
	g.Write(j)
	if err := g.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// A setup with every setting changed is well under a megabyte.
const maxSetup = 64 << 20

var errSetup = errors.New("This is not an NTNH setup. Ask for the .ntnh file again, or copy the whole code.")

// openSetup reads a shared file or code and throws out anything that does not belong in one.
func openSetup(b []byte) (*Setup, error) {
	if i := bytes.Index(b, []byte("NTNH1:")); i >= 0 {
		c := regexp.MustCompile(`[^A-Za-z0-9_\-]`).ReplaceAll(b[i+6:], nil)
		d, err := base64.RawURLEncoding.DecodeString(string(c))
		if err != nil {
			return nil, errSetup
		}
		b = d
	}
	g, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, errSetup
	}
	j, err := io.ReadAll(io.LimitReader(g, maxSetup+1))
	if err != nil {
		return nil, errSetup
	}
	if len(j) > maxSetup {
		return nil, errors.New("This setup is far too large to be real, so it was not opened.")
	}
	var s Setup
	if json.Unmarshal(j, &s) != nil || s.Format < 1 {
		return nil, errSetup
	}
	if s.Format > 1 {
		return nil, errors.New("This setup was made with a newer NTNH Launcher. Update your launcher first.")
	}
	s.Name = clip(plainText(s.Name), 40)
	okConf := func(l []ConfFile, dirs ...string) []ConfFile {
		var out []ConfFile
		for _, c := range l {
			in := false
			for _, d := range dirs {
				in = in || c.Path == d || strings.HasSuffix(d, "/") && strings.HasPrefix(c.Path, d)
			}
			if in && safeRel(c.Path) && isSetupText(c.Path) && !ownFiles.MatchString(c.Path) && len(c.Data) <= 1<<20 && utf8.Valid(c.Data) {
				for k, v := range c.Set {
					if strings.ContainsAny(v+k, "\r\n") {
						delete(c.Set, k)
					}
				}
				out = append(out, c)
			}
		}
		return out
	}
	s.Config = okConf(s.Config, "config/", "scripts/")
	if s.Graph != nil {
		s.Graph.Files = okConf(s.Graph.Files, append([]string{"shaderpacks/"}, graphicsFiles...)...)
		s.Graph.Options = oneLine(pick(s.Graph.Options, videoKeys))
	}
	if s.Keys != nil { // nil means "not shared", empty means "same as the pack"
		s.Keys = oneLine(pick(s.Keys, keyKeys))
	}
	if s.Sound != nil {
		s.Sound = oneLine(pick(s.Sound, soundKeys))
	}
	if s.Mods != nil {
		var l []*Source
		for _, m := range s.Mods.Added {
			if m != nil && hostAllowed(m.URL) && isMod(m.Path) && safeRel(m.Path) && strings.Count(m.Path, "/") == 1 {
				l = append(l, m)
			}
		}
		s.Mods.Added = l
		for k, o := range s.Mods.Changed {
			if !hostAllowed(o.Source.URL) || !isMod(o.Path) || !safeRel(o.Path) {
				delete(s.Mods.Changed, k)
			}
		}
	}
	if s.RAM != 0 {
		s.RAM = min(max(s.RAM, 2048), 32768)
	}
	var sv []Server
	for _, v := range s.Servers {
		if ad, err := cleanAddr(v.Addr); err == nil && len(sv) < 50 {
			sv = append(sv, Server{clip(plainText(v.Name), 60), ad})
		}
	}
	s.Servers = sv
	return &s, nil
}

func isSetupText(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".cfg", ".json", ".txt", ".properties", ".ini", ".yaml", ".yml", ".toml", ".xml", ".zs", ".conf":
		return true
	}
	return false
}

func oneLine(m KV) KV {
	for k, v := range m {
		if strings.ContainsAny(k+v, "\r\n") {
			delete(m, k)
		}
	}
	return m
}

type applyReport struct {
	Off     []string `json:"off"`
	On      []string `json:"on"`
	Added   []string `json:"added"`
	Changed []string `json:"changed"`
	Files   int      `json:"files"`
	Missing []string `json:"missing"`
	Notes   []string `json:"notes"`
}

// applySetup puts the chosen parts of a shared setup in place as one undoable step.
func (a *App) applySetup(ctx context.Context, t *Task, s *Setup, parts map[string]bool) (*applyReport, error) {
	if gameRunning(a.root) {
		return nil, errors.New("Close Minecraft first, then use the setup.")
	}
	rep := &applyReport{}
	var changes []change
	ov := map[string]*Override{}
	added := map[string]*Source{}
	a.mu.Lock()
	for k, v := range a.st.Overrides {
		ov[k] = v
	}
	for k, v := range a.st.Added {
		added[k] = v
	}
	sources := a.st.Sources
	a.mu.Unlock()
	set := a.st.Settings
	servers := append([]Server{}, a.st.Servers...)
	stage := a.own("staging-setup")
	os.RemoveAll(stage)
	defer os.RemoveAll(stage)
	n := 0
	put := func(rel string, data []byte) error {
		n++
		p := filepath.Join(stage, fmt.Sprint(n))
		if err := os.MkdirAll(stage, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
		changes = append(changes, change{rel: rel, staged: p})
		rep.Files++
		return nil
	}
	if parts["mods"] && s.Mods != nil {
		t.Stage("Matching mods", "mods", int64(len(s.Mods.Added)+len(s.Mods.Changed)))
		off := map[string]bool{}
		for _, x := range s.Mods.Off {
			off[x] = true
		}
		get := func(src Source) (string, *Source, error) {
			p, _, err := a.fetchMod(ctx, nil, &src)
			if err != nil {
				return "", nil, err
			}
			n++
			to := filepath.Join(stage, fmt.Sprint(n))
			return to, &src, moveFile(p, to)
		}
		done := map[string]bool{}
		for slug, o := range s.Mods.Changed {
			t.Add(1)
			src := sources[slug]
			if src == nil {
				continue
			}
			if c := ov[slug]; c != nil && c.Path == o.Path && c.Source.SHA256 == o.Source.SHA256 {
				continue
			}
			o.Source.Path = o.Path
			f, got, err := get(o.Source)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				rep.Missing = append(rep.Missing, prettyStem(o.Path))
				continue
			}
			cur := src.Path
			if c := ov[slug]; c != nil {
				cur = c.Path
			}
			on, of := a.place(cur)
			p := path.Dir(src.Path) + "/" + path.Base(o.Path)
			changes = append(changes, change{p + suffix(off[slug]), f, present(on, of, cur)})
			got.Path = p
			ov[slug] = &Override{Path: p, PackAt: src.Path, CRC: a.files[src.Path].CRC, Source: *got, Label: clip(o.Label, 60)}
			rep.Changed = append(rep.Changed, prettyStem(p))
			done[slug] = true
		}
		for slug, src := range sources {
			if done[slug] {
				continue
			}
			p := src.Path
			if c := ov[slug]; c != nil {
				p = c.Path
			}
			on, of := a.place(p)
			switch {
			case on && off[slug]:
				changes = append(changes, change{rel: p + ".disabled", staged: a.disk(p)})
				rep.Off = append(rep.Off, prettyStem(p))
			case !on && of && !off[slug]:
				changes = append(changes, change{rel: p, staged: a.disk(p + ".disabled")})
				rep.On = append(rep.On, prettyStem(p))
			}
		}
		ids := map[string]bool{}
		for _, m := range a.listMods() {
			for _, id := range m.IDs {
				ids[strings.ToLower(id)] = true
			}
		}
		for _, m := range s.Mods.Added {
			t.Add(1)
			if on, of := a.place(m.Path); on || of || isModern(m.Path) {
				continue
			}
			f, got, err := get(*m)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				logf("setup mod %s: %v", m.Path, err)
				rep.Missing = append(rep.Missing, prettyStem(m.Path))
				continue
			}
			in, _ := readModInfo(f)
			dup := false
			for _, id := range in.IDs {
				dup = dup || ids[strings.ToLower(id)]
				ids[strings.ToLower(id)] = true
			}
			if dup {
				continue
			}
			got.Path = m.Path
			changes = append(changes, change{rel: m.Path + suffix(contains(s.Mods.AddOff, m.Path)), staged: f})
			added[m.Path] = got
			rep.Added = append(rep.Added, prettyStem(m.Path))
		}
		for _, x := range s.Mods.Unknown {
			rep.Missing = append(rep.Missing, clip(x, 60))
		}
	}

	files := func(l []ConfFile) error {
		for _, c := range l {
			cur, err := os.ReadFile(a.disk(c.Path))
			if c.Set != nil {
				if err != nil {
					continue
				}
				a.markLists(c.Path, c.Set)
				if out, k := setKeys(c.Path, cur, c.Set); k > 0 {
					if err := put(c.Path, out); err != nil {
						return err
					}
				}
			} else if err != nil || !bytes.Equal(cur, c.Data) {
				if err := put(c.Path, c.Data); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if parts["config"] {
		if s.Pack != a.st.PackVersion && len(s.Config) > 0 {
			rep.Notes = append(rep.Notes, "The config came from NTNH "+clip(s.Pack, 20)+" and you have "+a.st.PackVersion+". Settings that no longer exist were skipped.")
		}
		if err := files(s.Config); err != nil {
			return nil, err
		}
	}
	opts := KV{}
	merge := func(m KV, re *regexp.Regexp) {
		if s.Diff && m != nil {
			for k, v := range pick(a.defaults(), re) {
				opts[k] = v
			}
		}
		for k, v := range m {
			opts[k] = v
		}
	}
	if parts["graphics"] && s.Graph != nil {
		merge(s.Graph.Options, videoKeys)
		if err := files(s.Graph.Files); err != nil {
			return nil, err
		}
		if s.Graph.Shader != "" && safeRel("shaderpacks/"+s.Graph.Shader) && !exists(a.disk("shaderpacks/"+s.Graph.Shader)) {
			rep.Notes = append(rep.Notes, "Their shader pack "+clip(s.Graph.Shader, 80)+" is not on this computer. Put it in the shaderpacks folder to get the same look.")
		}
	}
	if parts["controls"] {
		merge(s.Keys, keyKeys)
	}
	if parts["sound"] {
		merge(s.Sound, soundKeys)
	}
	if parts["resourcePacks"] && s.Packs != nil {
		var have []string
		for _, p := range s.Packs {
			if safeRel("resourcepacks/"+p) && exists(a.disk("resourcepacks/"+p)) {
				have = append(have, p)
			} else {
				rep.Notes = append(rep.Notes, "The resource pack "+clip(p, 80)+" is not on this computer.")
			}
		}
		if len(have) > 0 {
			opts["resourcePacks"] = jsonString(have)
		}
	}
	if len(opts) > 0 {
		cur, err := os.ReadFile(a.disk("options.txt"))
		if err != nil {
			cur, _ = os.ReadFile(a.disk("config/defaultoptions.txt"))
		}
		if out := writeOptions(cur, opts); !bytes.Equal(out, cur) {
			if err := put("options.txt", out); err != nil {
				return nil, err
			}
		}
	}
	if parts["memory"] && s.RAM > 0 {
		set.RAM = s.RAM
		if t := totalRAM(); t > 0 && set.RAM > t*3/4 {
			set.RAM = t / 2 / 512 * 512
			rep.Notes = append(rep.Notes, "Memory was set lower than theirs to fit this computer.")
		}
	}
	if parts["servers"] {
		for _, v := range s.Servers {
			dup := false
			for _, x := range servers {
				dup = dup || strings.EqualFold(x.Addr, v.Addr)
			}
			if !dup {
				servers = append(servers, v)
			}
		}
	}
	who := s.Name
	if who == "" {
		who = "a friend"
	}
	t.Stage("Putting the setup in place", "files", int64(len(changes)))
	err := a.commit("Setup from "+who, changes, t, func() {
		a.st.Overrides, a.st.Added, a.st.Settings, a.st.Servers = ov, added, set, servers
	})
	return rep, err
}

// ---- bringing over an NTNH from another launcher ----

type Other struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Worlds  int    `json:"worlds"`
	Bytes   int64  `json:"bytes"`
}

func looksNTNH(dir string) bool {
	return exists(filepath.Join(dir, "mods")) && exists(filepath.Join(dir, "config", "CustomMainMenu", "mainmenu.json")) && exists(filepath.Join(dir, "config", "hbmConfig"))
}

func otherAt(dir string) *Other {
	if sub := filepath.Join(dir, ".minecraft"); !looksNTNH(dir) && looksNTNH(sub) {
		dir = sub
	}
	if !looksNTNH(dir) {
		return nil
	}
	o := &Other{Path: dir, Name: filepath.Base(dir)}
	if o.Name == ".minecraft" {
		o.Name = filepath.Base(filepath.Dir(dir))
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config", "txloader", "forceload", "mainmenu", "version.txt"))
	if m := regexp.MustCompile(`\d+\.\d+(\.\d+)?`).Find(b); m != nil {
		o.Version = string(m)
	}
	l, _ := os.ReadDir(filepath.Join(dir, "saves"))
	for _, e := range l {
		if exists(filepath.Join(dir, "saves", e.Name(), "level.dat")) {
			o.Worlds++
		}
	}
	o.Bytes = dirSize(filepath.Join(dir, "saves"))
	return o
}

func (a *App) others() []*Other {
	res := []*Other{}
	seen := map[string]bool{strings.ToLower(a.game()): true}
	for _, base := range instanceFolders() {
		l, _ := os.ReadDir(base)
		for _, e := range l {
			if !e.IsDir() {
				continue
			}
			if o := otherAt(filepath.Join(base, e.Name())); o != nil && !seen[strings.ToLower(o.Path)] {
				seen[strings.ToLower(o.Path)] = true
				res = append(res, o)
			}
		}
	}
	return res
}

func (a *App) bringOver(ctx context.Context, t *Task, dir string, parts map[string]bool) (any, error) {
	o := otherAt(dir)
	if o == nil {
		return nil, errors.New("There is no NTNH in that folder.")
	}
	if gameRunning(a.root) {
		return nil, errors.New("Close Minecraft first.")
	}
	rep := &applyReport{}
	// Worlds and maps are copied next to what is here; nothing is overwritten.
	type cp struct{ from, to string }
	var copies []cp
	var total int64
	tree := func(sub, as string) {
		root := filepath.Join(o.Path, sub)
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() == "session.lock" || !d.Type().IsRegular() {
				return nil
			}
			r, _ := filepath.Rel(root, p)
			to := filepath.Join(a.disk(as), r)
			if exists(to) {
				return nil
			}
			if i, e := d.Info(); e == nil {
				total += i.Size()
			}
			copies = append(copies, cp{p, to})
			return nil
		})
	}
	t.Stage("Looking at "+o.Name, "", 0)
	worlds := 0
	if parts["worlds"] {
		l, _ := os.ReadDir(filepath.Join(o.Path, "saves"))
		for _, e := range l {
			if !exists(filepath.Join(o.Path, "saves", e.Name(), "level.dat")) {
				continue
			}
			as := e.Name()
			for i := 2; exists(a.disk("saves/" + as)); i++ {
				as = fmt.Sprintf("%s (%d)", e.Name(), i)
			}
			tree(filepath.Join("saves", e.Name()), "saves/"+as)
			worlds++
		}
		for _, d := range []string{"XaeroWaypoints", "XaeroWorldMap", "schematics"} {
			tree(d, d)
		}
	}
	if parts["packs"] {
		tree("shaderpacks", "shaderpacks")
		l, _ := os.ReadDir(filepath.Join(o.Path, "resourcepacks"))
		for _, e := range l {
			if !exists(a.disk("resourcepacks/" + e.Name())) {
				if e.IsDir() {
					tree(filepath.Join("resourcepacks", e.Name()), "resourcepacks/"+e.Name())
				} else {
					copies = append(copies, cp{filepath.Join(o.Path, "resourcepacks", e.Name()), a.disk("resourcepacks/" + e.Name())})
				}
			}
		}
	}
	if free := freeSpace(a.root); free > 0 && free < total+500<<20 {
		return nil, fmt.Errorf("not enough free space: this needs about %d MB", total>>20)
	}
	t.Stage("Copying worlds and packs", "bytes", total)
	for _, c := range copies {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err := copyFile(c.from, c.to); err != nil {
			return nil, err
		}
		if s, err := os.Stat(c.to); err == nil {
			t.Add(s.Size())
		}
	}
	var changes []change
	added := map[string]*Source{}
	stage := a.own("staging-setup")
	os.RemoveAll(stage)
	defer os.RemoveAll(stage)
	n := 0
	put := func(rel string, from string, data []byte) error {
		n++
		p := filepath.Join(stage, fmt.Sprint(n))
		if err := os.MkdirAll(stage, 0o755); err != nil {
			return err
		}
		if from != "" {
			if err := copyFile(from, p); err != nil {
				return err
			}
		} else if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
		changes = append(changes, change{rel: rel, staged: p})
		return nil
	}
	if parts["mods"] {
		t.Stage("Matching mods", "", 0)
		type have struct {
			p  string
			on bool
		}
		theirs := map[string]have{}
		var infos []*ModInfo
		var ps []have
		for _, sub := range []string{"mods", "mods/1.7.10"} {
			l, _ := os.ReadDir(filepath.Join(o.Path, filepath.FromSlash(sub)))
			for _, e := range l {
				nm := sub + "/" + e.Name()
				q, off := strings.CutSuffix(nm, ".disabled")
				if e.IsDir() || !isMod(q) || q == quickJoinJar {
					continue
				}
				in, err := readModInfo(filepath.Join(o.Path, filepath.FromSlash(nm)))
				if err != nil {
					in = &ModInfo{}
				}
				infos = append(infos, in)
				ps = append(ps, have{nm, !off})
				for _, id := range in.IDs {
					k := strings.ToLower(id)
					if h, ok := theirs[k]; !ok || !h.on {
						theirs[k] = have{nm, !off}
					}
				}
				k := "file:" + stem(nm)
				if h, ok := theirs[k]; !ok || !h.on {
					theirs[k] = have{nm, !off}
				}
			}
		}
		mine := map[string]bool{}
		for _, m := range a.listMods() {
			on, found := false, false
			for _, id := range m.IDs {
				mine[strings.ToLower(id)] = true
				if h, ok := theirs[strings.ToLower(id)]; ok {
					found, on = true, on || h.on
				}
			}
			mine["file:"+stem(m.Path)] = true
			if h, ok := theirs["file:"+stem(m.Path)]; ok {
				found, on = true, on || h.on
			}
			if m.Kind == "added" || m.Kind == "launcher" {
				continue
			}
			if !found && o.Version != a.st.PackVersion {
				continue // a mod this pack version brought in, not one they removed
			}
			if on != m.On {
				if on {
					changes = append(changes, change{rel: m.Path, staged: a.disk(m.Path + ".disabled")})
					rep.On = append(rep.On, m.Name)
				} else {
					changes = append(changes, change{rel: m.Path + ".disabled", staged: a.disk(m.Path)})
					rep.Off = append(rep.Off, m.Name)
				}
			}
		}
		for i, h := range ps {
			if !h.on {
				continue
			}
			dup := mine["file:"+stem(h.p)]
			for _, id := range infos[i].IDs {
				dup = dup || mine[strings.ToLower(id)]
			}
			nm := path.Base(h.p)
			// Libraries that mods unpack by themselves come back on their own.
			if dup || !safeRel("mods/"+nm) || len(infos[i].IDs) == 0 && !infos[i].Core {
				continue
			}
			for _, id := range infos[i].IDs {
				mine[strings.ToLower(id)] = true
			}
			if err := put("mods/"+nm, filepath.Join(o.Path, filepath.FromSlash(h.p)), nil); err != nil {
				return nil, err
			}
			added["mods/"+nm] = nil
			rep.Added = append(rep.Added, prettyStem(nm))
		}
	}
	if parts["settings"] {
		t.Stage("Copying settings", "", 0)
		// Shader settings sit next to the shader. The pack ships defaults under the same names,
		// so these have to replace what is there.
		sh, _ := os.ReadDir(filepath.Join(o.Path, "shaderpacks"))
		for _, e := range sh {
			rel := "shaderpacks/" + e.Name()
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".txt") || !safeRel(rel) {
				continue
			}
			theirs, err := os.ReadFile(filepath.Join(o.Path, "shaderpacks", e.Name()))
			if mine, e2 := os.ReadFile(a.disk(rel)); err != nil || e2 == nil && bytes.Equal(mine, theirs) {
				continue
			}
			if err := put(rel, "", theirs); err != nil {
				return nil, err
			}
		}
		for _, f := range []string{"options.txt", "optionsnf.txt", "servers.dat"} {
			if p := filepath.Join(o.Path, f); exists(p) {
				if err := put(f, p, nil); err != nil {
					return nil, err
				}
			}
		}
		l, _ := os.ReadDir(filepath.Join(o.Path, "config"))
		for _, e := range l {
			// Settings of mods that this copy has never run
			if !e.IsDir() && confPath("config/"+e.Name()) && !exists(a.disk("config/"+e.Name())) {
				if err := put("config/"+e.Name(), filepath.Join(o.Path, "config", e.Name()), nil); err != nil {
					return nil, err
				}
			}
		}
		for _, f := range []string{"config/angelica-options.json", "config/shaders.properties"} {
			if p := filepath.Join(o.Path, filepath.FromSlash(f)); exists(p) {
				if err := put(f, p, nil); err != nil {
					return nil, err
				}
			}
		}
		if o.Version == a.st.PackVersion {
			diff, _ := a.configDiff(o.Path)
			for _, c := range diff {
				data := c.Data
				if c.Set != nil {
					cur, err := os.ReadFile(a.disk(c.Path))
					if err != nil {
						continue
					}
					k := 0
					if data, k = setKeys(c.Path, cur, c.Set); k == 0 {
						continue
					}
				}
				if err := put(c.Path, "", data); err != nil {
					return nil, err
				}
			}
			rep.Files = len(diff)
		} else {
			rep.Notes = append(rep.Notes, "Mod config files were left alone, because that copy is NTNH "+o.Version+" and this one is "+a.st.PackVersion+".")
		}
	}
	t.Stage("Putting everything in place", "files", int64(len(changes)))
	var err error
	if len(changes) > 0 {
		err = a.commit("Bringing over "+o.Name, changes, t, func() {})
	}
	return map[string]any{"report": rep, "worlds": worlds}, err
}
