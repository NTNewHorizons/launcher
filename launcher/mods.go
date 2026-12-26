package main

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Mod struct {
	Path    string   `json:"path"` // inside the game folder, without .disabled
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Desc    string   `json:"desc"`
	Authors string   `json:"authors"`
	On      bool     `json:"on"`
	Kind    string   `json:"kind"` // pack, changed, added
	Private bool     `json:"private"`
	IDs     []string `json:"ids"`
	Needs   []string `json:"needs"`
	Core    bool     `json:"core"`
	Size    int64    `json:"size"`
	Slug    string   `json:"slug"`
	Update  *Update  `json:"update,omitempty"`
	Hold    string   `json:"hold,omitempty"`
	Link    string   `json:"link,omitempty"`
}

type Update struct {
	Label string  `json:"label"`
	Src   *Source `json:"src"`
	Page  string  `json:"page"`
}

type updateCache struct {
	mu      sync.Mutex
	At      time.Time          `json:"at"`
	ByPath  map[string]*Update `json:"byPath"`
	Failed  int                `json:"failed"`
	Checked int                `json:"checked"`
}

// privateMod recognises builds that say about themselves that they may not be passed on. Those never go into a share.
func privateMod(name, desc string) bool {
	return strings.Contains(strings.ToLower(desc), "do not redistribute") || strings.Contains(strings.ToLower(name), "(private")
}

func (a *App) privateIDs() (ids []string) {
	for _, m := range a.listMods() {
		if m.Kind == "added" && m.Private {
			ids = append(ids, m.IDs...)
		}
	}
	return
}

func mentions(key string, ids []string) bool {
	for _, id := range ids {
		if len(id) >= 3 && strings.Contains(strings.ToLower(key), strings.ToLower(id)) {
			return true
		}
	}
	return false
}

const quickJoinJar = "mods/ntnh-quickjoin.jar"

func (a *App) scan() map[string]bool {
	res := map[string]bool{} // path -> on
	for _, sub := range []string{"mods", "mods/1.7.10"} {
		l, _ := os.ReadDir(a.disk(sub))
		for _, e := range l {
			n := e.Name()
			if e.IsDir() {
				continue
			}
			p := sub + "/" + n
			if isMod(p) {
				res[p] = true
			} else if q, ok := strings.CutSuffix(p, ".disabled"); ok && isMod(q) && !res[q] {
				res[q] = false
			}
		}
	}
	delete(res, quickJoinJar)
	return res
}

func (a *App) listMods() []*Mod {
	disk := a.scan()
	a.mu.Lock()
	pack := map[string]string{}
	over := map[string]*Override{}
	src := map[string]*Source{}
	for slug, s := range a.st.Sources {
		if o := a.st.Overrides[slug]; o != nil {
			pack[o.Path], over[o.Path], src[o.Path] = slug, o, &o.Source
		} else {
			pack[s.Path], src[s.Path] = slug, s
		}
	}
	for p, s := range a.st.Added {
		if src[p] == nil {
			src[p] = s
		}
	}
	a.mu.Unlock()
	paths := make([]string, 0, len(disk))
	for p := range disk {
		paths = append(paths, p)
	}
	res := make([]*Mod, len(paths))
	parallel(max(2, runtime.NumCPU()/2), len(paths), func(i int) {
		p := paths[i]
		on := disk[p]
		in := a.modInfo(p + suffix(!on))
		m := &Mod{Path: p, Name: strings.TrimSpace(in.Name), Version: in.Version, Desc: in.Desc, Authors: in.Authors, On: on, IDs: in.IDs, Needs: in.Needs, Core: in.Core, Kind: "added", Private: privateMod(in.Name, in.Desc)}
		if m.Name == "" || strings.Contains(m.Name, "${") {
			m.Name = prettyStem(p)
		}
		if st, err := os.Stat(a.disk(p + suffix(!on))); err == nil {
			m.Size = st.Size()
		}
		if s, ok := pack[p]; ok {
			m.Kind, m.Slug = "pack", s
			if over[p] != nil {
				m.Kind = "changed"
			}
		}
		if m.Kind == "added" && isModern(p) {
			m.Kind = "launcher"
		}
		if s := src[p]; s != nil {
			if s.Hold != nil {
				m.Hold = fmt.Sprint(s.Hold)
			}
			m.Link = sourcePage(s)
		}
		res[i] = m
	})
	a.saveModInfo()
	a.upd.mu.Lock()
	for _, m := range res {
		if m.Kind != "launcher" {
			m.Update = a.upd.ByPath[m.Path]
		}
	}
	a.upd.mu.Unlock()
	res = slices.DeleteFunc(res, func(m *Mod) bool { return m.Kind == "added" && unpacked(m.Path) })
	sort.Slice(res, func(i, j int) bool { return strings.ToLower(res[i].Name) < strings.ToLower(res[j].Name) })
	return res
}

// unpacked reports sound libraries that OpenFM, a radio mod in the pack, writes
// into the mods folder at every start. Nobody added them, so they are not listed or shared.
func unpacked(p string) bool {
	switch strings.ToLower(filepath.Base(p)) {
	case "jaad-0.8.5.jar", "mp3spi-1.9.5-1.jar", "vorbisspi-1.0.3-1.jar":
		return true
	}
	return false
}

func sourcePage(s *Source) string {
	switch {
	case s.Project != "":
		return "https://github.com/" + s.Project
	case s.ModID != "":
		return "https://modrinth.com/mod/" + s.ModID
	case s.CFProj != 0:
		return fmt.Sprintf("https://www.curseforge.com/projects/%d", s.CFProj)
	}
	return ""
}

type modRef struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// related finds what else has to change for a switch to be safe: mods that need this one when
// turning it off, or mods it needs when turning it on.
func related(list []*Mod, p string, on bool) []modRef {
	owner := map[string][]*Mod{}
	var start *Mod
	for _, m := range list {
		if m.Path == p {
			start = m
		}
		for _, id := range m.IDs {
			owner[strings.ToLower(id)] = append(owner[strings.ToLower(id)], m)
		}
	}
	if start == nil {
		return nil
	}
	seen := map[*Mod]bool{start: true}
	var out []modRef
	queue := []*Mod{start}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if on {
			for _, n := range c.Needs {
				have := false
				for _, o := range owner[strings.ToLower(n)] {
					have = have || o.On || seen[o]
				}
				if o := owner[strings.ToLower(n)]; !have && len(o) > 0 {
					seen[o[0]] = true
					out = append(out, modRef{o[0].Path, o[0].Name})
					queue = append(queue, o[0])
				}
			}
			continue
		}
		for _, m := range list {
			if !m.On || seen[m] {
				continue
			}
			for _, n := range m.Needs {
				mine, other := false, false
				for _, o := range owner[strings.ToLower(n)] {
					if o == c {
						mine = true
					} else if o.On && !seen[o] {
						other = true
					}
				}
				if mine && !other {
					seen[m] = true
					out = append(out, modRef{m.Path, m.Name})
					queue = append(queue, m)
					break
				}
			}
		}
	}
	return out
}

func (a *App) setMod(p string, on bool) error {
	if !isMod(p) || !safeRel(p) {
		return errors.New("Unknown mod.")
	}
	isOn, isOff := a.place(p)
	if on == isOn && !(on && isOff && !isOn) {
		if isOn || isOff {
			return nil
		}
	}
	if !isOn && !isOff {
		return errors.New("That mod file is gone. Refresh the list.")
	}
	if on {
		return moveFile(a.disk(p+".disabled"), a.disk(p))
	}
	return moveFile(a.disk(p), a.disk(p+".disabled"))
}

// fixClashes switches off added mods that the pack now ships itself; two copies of one mod
// stop the game from starting.
func (a *App) fixClashes() []string {
	var out []string
	list := a.listMods()
	rank := map[string]int{"pack": 0, "changed": 1, "launcher": 2, "added": 3}
	sort.SliceStable(list, func(i, j int) bool { return rank[list[i].Kind] < rank[list[j].Kind] })
	have := map[string]*Mod{}
	for _, m := range list {
		if !m.On {
			continue
		}
		dup := false
		for _, id := range m.IDs {
			if o := have[strings.ToLower(id)]; o != nil && m.Kind != "pack" {
				dup = true
			}
		}
		if dup {
			if a.setMod(m.Path, false) == nil {
				out = append(out, m.Name)
			}
			continue
		}
		for _, id := range m.IDs {
			have[strings.ToLower(id)] = m
		}
	}
	return out
}

// ---- newest versions ----

var numRe = regexp.MustCompile(`\d+`)

// newer compares version labels by their numbers; an unclear case counts as not newer.
func newer(a, b string) bool {
	x, y := numRe.FindAllString(a, -1), numRe.FindAllString(b, -1)
	for i := 0; i < len(x) || i < len(y); i++ {
		var p, q int64
		if i < len(x) {
			p, _ = strconv.ParseInt(x[i], 10, 64)
		}
		if i < len(y) {
			q, _ = strconv.ParseInt(y[i], 10, 64)
		}
		if p != q {
			return p > q
		}
	}
	return false
}

func ghTag(u string) string {
	p := strings.Split(u, "/")
	for i := range p {
		if p[i] == "download" && i+1 < len(p) {
			t, _ := url.PathUnescape(p[i+1])
			return t
		}
	}
	return ""
}

var noRedirect = &http.Client{Transport: client.Transport, Timeout: 30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func latestTag(ctx context.Context, project string) (string, error) {
	rq, err := http.NewRequestWithContext(ctx, "HEAD", rewriteURL("https://github.com/"+project+"/releases/latest"), nil)
	if err != nil {
		return "", err
	}
	rq.Header.Set("User-Agent", userAgent)
	rs, err := noRedirect.Do(rq)
	if err != nil {
		return "", err
	}
	rs.Body.Close()
	if rs.StatusCode >= 400 {
		return "", &httpError{rs.StatusCode, "https://github.com/"}
	}
	_, t, ok := strings.Cut(rs.Header.Get("Location"), "/releases/tag/")
	if !ok {
		return "", errors.New("no release")
	}
	return url.PathUnescape(t)
}

var junkJar = regexp.MustCompile(`(?i)[-_.](sources?|src|dev|deobf|api|javadoc|preshadow|prestub|slim|unmapped)(-preshadow)?\.jar$`)

type asset struct{ Name, URL string }

func ghAssets(ctx context.Context, project, tag string) ([]asset, error) {
	var r struct {
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := getJSON(ctx, "https://api.github.com/repos/"+project+"/releases/tags/"+url.PathEscape(tag), &r); err == nil {
		var l []asset
		for _, x := range r.Assets {
			l = append(l, asset{x.Name, x.URL})
		}
		return l, nil
	}
	// The API allows 60 requests an hour; the release page itself lists the same files.
	b, err := getBytes(ctx, "https://github.com/"+project+"/releases/expanded_assets/"+url.PathEscape(tag), 4<<20)
	if err != nil {
		return nil, err
	}
	var l []asset
	for _, m := range regexp.MustCompile(`href="(/`+regexp.QuoteMeta(project)+`/releases/download/[^"]+)"`).FindAllStringSubmatch(string(b), -1) {
		n, _ := url.PathUnescape(path.Base(m[1]))
		l = append(l, asset{n, "https://github.com" + m[1]})
	}
	return l, nil
}

// pickAsset finds the jar that continues the one in use.
func pickAsset(l []asset, current string) *asset {
	want := stem(current)
	old := strings.Contains(current, "1.7.10")
	var best *asset
	for i := range l {
		n := l[i].Name
		if !strings.HasSuffix(strings.ToLower(n), ".jar") || junkJar.MatchString(n) || !safeRel("mods/"+n) {
			continue
		}
		if stem(n) != want || regexp.MustCompile(`(?i)\b(mc)?1\.(8|9|1\d|2\d)(\.\d+)?\b`).MatchString(strings.ReplaceAll(n, "_", "-")) && old && !strings.Contains(n, "1.7.10") {
			continue
		}
		if best == nil || len(n) < len(best.Name) {
			best = &l[i]
		}
	}
	return best
}

type mrVersion struct {
	ID       string    `json:"id"`
	Project  string    `json:"project_id"`
	Name     string    `json:"name"`
	Number   string    `json:"version_number"`
	Type     string    `json:"version_type"`
	At       time.Time `json:"date_published"`
	Game     []string  `json:"game_versions"`
	Loaders  []string  `json:"loaders"`
	Files    []mrFile  `json:"files"`
	Requires []struct {
		Project string `json:"project_id"`
		Version string `json:"version_id"`
		Type    string `json:"dependency_type"`
	} `json:"dependencies"`
}

type mrFile struct {
	URL     string `json:"url"`
	Name    string `json:"filename"`
	Primary bool   `json:"primary"`
	Size    int64  `json:"size"`
	Hashes  struct {
		SHA1 string `json:"sha1"`
	} `json:"hashes"`
}

func (v *mrVersion) file() *mrFile {
	for i := range v.Files {
		if v.Files[i].Primary {
			return &v.Files[i]
		}
	}
	if len(v.Files) > 0 {
		return &v.Files[0]
	}
	return nil
}

func mrVersions(ctx context.Context, project string) ([]mrVersion, error) {
	var l []mrVersion
	err := getJSON(ctx, "https://api.modrinth.com/v2/project/"+url.PathEscape(project)+"/version?game_versions="+url.QueryEscape(`["1.7.10"]`)+"&loaders="+url.QueryEscape(`["forge"]`), &l)
	sort.SliceStable(l, func(i, j int) bool { return l[i].At.After(l[j].At) })
	return l, err
}

type cfFile struct {
	ID       int      `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Versions []string `json:"versions"`
}

func cfFiles(ctx context.Context, project int) ([]cfFile, error) {
	var r struct {
		Files []cfFile `json:"files"`
	}
	err := getJSON(ctx, fmt.Sprintf("https://api.cfwidget.com/%d", project), &r)
	var l []cfFile
	for _, f := range r.Files {
		if contains(f.Versions, "1.7.10") && strings.HasSuffix(strings.ToLower(f.Name), ".jar") && !junkJar.MatchString(f.Name) {
			l = append(l, f)
		}
	}
	sort.Slice(l, func(i, j int) bool { return l[i].ID > l[j].ID })
	return l, err
}

func cfURL(f cfFile) string {
	return fmt.Sprintf("https://edge.forgecdn.net/files/%d/%d/%s", f.ID/1000, f.ID%1000, url.PathEscape(f.Name))
}

// findUpdate looks for a newer build of one mod. nil means it is the newest.
func findUpdate(ctx context.Context, s *Source, cur string) (*Update, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	switch {
	case s.Project != "":
		have := ghTag(s.URL)
		tag, err := latestTag(ctx, s.Project)
		if err != nil || have == "" || tag == have || !newer(tag, have) {
			return nil, err
		}
		n := *s
		n.URL, n.SHA256, n.Hold = "", "", nil
		return &Update{Label: tag, Src: &n, Page: "https://github.com/" + s.Project + "/releases/tag/" + url.PathEscape(tag)}, nil
	case s.ModID != "":
		l, err := mrVersions(ctx, s.ModID)
		if err != nil {
			return nil, err
		}
		var have *mrVersion
		for i := range l {
			if l[i].ID == s.Version {
				have = &l[i]
			}
		}
		for i := range l {
			v := &l[i]
			f := v.file()
			if v.ID == s.Version {
				return nil, nil
			}
			if f == nil || v.Type != "release" && (have == nil || have.Type == "release") || stem(f.Name) != stem(cur) {
				continue
			}
			n := *s
			n.URL, n.Version, n.SHA256, n.Path, n.Hold = f.URL, v.ID, "", "mods/"+f.Name, nil
			return &Update{Label: v.Number, Src: &n, Page: "https://modrinth.com/mod/" + s.ModID + "/version/" + v.ID}, nil
		}
	case s.CFProj != 0:
		l, err := cfFiles(ctx, s.CFProj)
		if err != nil {
			return nil, err
		}
		rel := true
		for _, f := range l {
			if f.ID == s.CFFile {
				rel = f.Type == "release"
			}
		}
		for _, f := range l {
			if f.ID <= s.CFFile {
				break
			}
			if rel && f.Type != "release" || stem(f.Name) != stem(cur) {
				continue
			}
			n := *s
			n.URL, n.CFFile, n.SHA256, n.Path, n.Hold = cfURL(f), f.ID, "", "mods/"+f.Name, nil
			return &Update{Label: strings.TrimSuffix(f.Name, ".jar"), Src: &n, Page: fmt.Sprintf("https://www.curseforge.com/projects/%d", s.CFProj)}, nil
		}
	}
	return nil, nil
}

func (a *App) checkModUpdates(ctx context.Context, t *Task) (any, error) {
	type job struct {
		p string
		s *Source
	}
	var jobs []job
	a.mu.Lock()
	for slug, s := range a.st.Sources {
		p := s.Path
		if o := a.st.Overrides[slug]; o != nil {
			p, s = o.Path, &o.Source
		}
		if s.Hold == nil {
			jobs = append(jobs, job{p, s})
		}
	}
	for p, s := range a.st.Added {
		jobs = append(jobs, job{p, s})
	}
	a.mu.Unlock()
	t.Stage("Asking each mod's page for newer versions", "mods", int64(len(jobs)))
	found := map[string]*Update{}
	var mu sync.Mutex
	failed := 0
	parallel(8, len(jobs), func(i int) {
		defer t.Add(1)
		if ctx.Err() != nil {
			return
		}
		u, err := findUpdate(ctx, jobs[i].s, jobs[i].p)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			failed++
			logf("update check %s: %v", jobs[i].p, err)
		} else if u != nil {
			found[jobs[i].p] = u
		}
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if failed == len(jobs) && failed > 0 {
		return nil, errors.New("none of the mod pages could be reached; check your internet connection")
	}
	a.upd.mu.Lock()
	a.upd.At, a.upd.ByPath, a.upd.Failed, a.upd.Checked = time.Now(), found, failed, len(jobs)
	a.upd.mu.Unlock()
	return map[string]int{"found": len(found), "failed": failed, "checked": len(jobs)}, nil
}

// fetchMod downloads one mod file and makes sure it is one.
func (a *App) fetchMod(ctx context.Context, t *Task, s *Source) (string, *ModInfo, error) {
	if !hostAllowed(s.URL) {
		return "", nil, errors.New("that download address is not one of the known mod sites")
	}
	name, _ := url.PathUnescape(path.Base(strings.SplitN(s.URL, "?", 2)[0]))
	if s.Path != "" {
		name = path.Base(s.Path)
	}
	if !isMod("mods/"+name) || !safeRel("mods/"+name) {
		return "", nil, errors.New("that download is not a mod file")
	}
	tmp := filepath.Join(a.own("staging-mod"), name)
	if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
		return "", nil, err
	}
	var add func(int64)
	if t != nil {
		add = t.Add
	}
	if err := download(ctx, s.URL, tmp, add); err != nil {
		return "", nil, err
	}
	sum, err := hashFile(tmp, sha256.New())
	if err != nil {
		return "", nil, err
	}
	if s.SHA256 != "" && !strings.EqualFold(sum, s.SHA256) {
		os.Remove(tmp)
		return "", nil, errors.New(name + " does not match its expected fingerprint, so it was not used")
	}
	s.SHA256 = sum
	s.Path = "mods/" + name
	info, err := readModInfo(tmp)
	if err != nil {
		os.Remove(tmp)
		return "", nil, fmt.Errorf("%s: %w", name, err)
	}
	return tmp, info, nil
}

type hasher interface {
	io.Writer
	Sum([]byte) []byte
}

func hashFile(p string, h hasher) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sha1File(p string) string { s, _ := hashFile(p, sha1.New()); return s }

// updateMod swaps one mod for its newest version, keeping the pack's file for going back.
func (a *App) updateMod(ctx context.Context, t *Task, p string) (any, error) {
	if gameRunning(a.root) {
		return nil, errors.New("Close Minecraft first, then update the mod.")
	}
	a.upd.mu.Lock()
	u := a.upd.ByPath[p]
	a.upd.mu.Unlock()
	if u == nil {
		return nil, errors.New("Check for newer versions first.")
	}
	t.Stage("Downloading "+prettyStem(p), "bytes", 0)
	s := *u.Src
	if s.URL == "" {
		l, err := ghAssets(ctx, s.Project, u.Label)
		if err != nil {
			return nil, err
		}
		as := pickAsset(l, path.Base(p))
		if as == nil {
			return nil, fmt.Errorf("version %s has no file that fits this pack; see %s", u.Label, u.Page)
		}
		s.URL, s.Path = as.URL, "mods/"+as.Name
	}
	if err := a.swapMod(ctx, t, p, &s, u.Label); err != nil {
		return nil, err
	}
	a.upd.mu.Lock()
	delete(a.upd.ByPath, p)
	a.upd.mu.Unlock()
	return map[string]string{"path": s.Path, "label": u.Label}, nil
}

func (a *App) swapMod(ctx context.Context, t *Task, p string, s *Source, label string) error {
	tmp, info, err := a.fetchMod(ctx, t, s)
	if err != nil {
		return err
	}
	on, off := a.place(p)
	if on || off {
		old := a.modInfo(p + suffix(!on))
		if len(old.IDs) > 0 && len(info.IDs) > 0 && !overlap(old.IDs, info.IDs) {
			os.Remove(tmp)
			return errors.New("the download turned out to be a different mod, so it was not used")
		}
	}
	s.Path = path.Dir(p) + "/" + path.Base(s.Path)
	if s.Path != p {
		if o, f := a.place(s.Path); o || f {
			return errors.New("that version is already in the mods folder")
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	slug, ov := a.slugOf(p)
	crc := uint32(0)
	if slug != "" {
		packAt := a.st.Sources[slug].Path
		if ov != nil {
			crc = ov.CRC
			if err := removeMod(a, p); err != nil {
				return err
			}
		} else {
			crc = a.files[packAt].CRC
			if on || off {
				if err := moveFile(a.disk(p+suffix(!on)), a.oldMod(slug)); err != nil {
					return err
				}
			}
		}
		if err := moveFile(tmp, a.disk(s.Path+suffix(!on && off))); err != nil {
			return err
		}
		a.st.Overrides[slug] = &Override{Path: s.Path, PackAt: packAt, CRC: crc, Source: *s, Label: label}
		return a.save()
	}
	if err := removeMod(a, p); err != nil {
		return err
	}
	if err := moveFile(tmp, a.disk(s.Path+suffix(!on && off))); err != nil {
		return err
	}
	delete(a.st.Added, p)
	a.st.Added[s.Path] = s
	return a.save()
}

func (a *App) oldMod(slug string) string {
	return filepath.Join(a.own("packmods"), safeName(slug)+".jar")
}

func removeMod(a *App, p string) error {
	for _, x := range []string{p, p + ".disabled"} {
		if exists(a.disk(x)) {
			if err := moveFile(a.disk(x), a.own("removed", path.Base(p))); err != nil {
				return err
			}
		}
	}
	return nil
}

func overlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if strings.EqualFold(x, y) {
				return true
			}
		}
	}
	return false
}

// slugOf finds the pack mod behind a file. The caller holds mu.
func (a *App) slugOf(p string) (string, *Override) {
	for slug, o := range a.st.Overrides {
		if o.Path == p && a.st.Sources[slug] != nil {
			return slug, o
		}
	}
	for slug, s := range a.st.Sources {
		if s.Path == p && a.st.Overrides[slug] == nil {
			return slug, nil
		}
	}
	return "", nil
}

// packVersion puts the pack's own version of a mod back.
func (a *App) packVersion(ctx context.Context, t *Task, p string) (any, error) {
	if gameRunning(a.root) {
		return nil, errors.New("Close Minecraft first.")
	}
	a.mu.Lock()
	slug, ov := a.slugOf(p)
	var s Source
	var sum FileSum
	if ov != nil {
		s = *a.st.Sources[slug]
		sum = a.files[s.Path]
	}
	a.mu.Unlock()
	if ov == nil {
		return nil, errors.New("This mod already is the pack's version.")
	}
	home := s.Path
	from := a.oldMod(slug)
	if got, err := fileSum(from); err != nil || got != sum {
		t.Stage("Downloading "+prettyStem(home), "bytes", 0)
		if s.URL == "" {
			s.URL = "https://raw.githubusercontent.com/" + packRepo + "/" + url.PathEscape(a.packRef()) + "/" + (&url.URL{Path: home}).EscapedPath()
		}
		tmp, _, err := a.fetchMod(ctx, t, &s)
		if err != nil {
			return nil, err
		}
		from = tmp
	}
	on, _ := a.place(p)
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := removeMod(a, p); err != nil {
		return nil, err
	}
	if err := moveFile(from, a.disk(home+suffix(!on))); err != nil {
		return nil, err
	}
	delete(a.st.Overrides, slug)
	return map[string]string{"path": home}, a.save()
}

// deleteMod takes an added mod out; pack mods are only switched off.
func (a *App) deleteMod(p string) error {
	if !isMod(p) || !safeRel(p) {
		return errors.New("Unknown mod.")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s, _ := a.slugOf(p); s != "" {
		return errors.New("This mod is part of the pack. Turn it off instead.")
	}
	if err := removeMod(a, p); err != nil {
		return err
	}
	delete(a.st.Added, p)
	return a.save()
}

// ---- adding mods ----

// place1 puts a checked download into the mods folder unless the same mod is there already.
func (a *App) place1(tmp string, s *Source, info *ModInfo, quiet bool) (string, error) {
	if o, f := a.place(s.Path); o || f {
		os.Remove(tmp)
		if quiet {
			return "", nil
		}
		return "", errors.New("that mod is already in your list")
	}
	for _, m := range a.listMods() {
		if overlap(m.IDs, info.IDs) {
			os.Remove(tmp)
			if quiet {
				return "", nil
			}
			return "", fmt.Errorf("you already have %s; two copies would stop the game from starting", m.Name)
		}
	}
	if err := moveFile(tmp, a.disk(s.Path)); err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s.URL != "" {
		a.st.Added[s.Path] = s
	}
	n := info.Name
	if n == "" {
		n = prettyStem(s.Path)
	}
	return n, a.save()
}

func (a *App) addFile(name string, body io.Reader) (string, error) {
	if gameRunning(a.root) {
		return "", errors.New("Close Minecraft first, then add mods.")
	}
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if !isMod("mods/"+name) || !safeRel("mods/"+name) {
		return "", errors.New("Pick a mod file ending in .jar.")
	}
	tmp := filepath.Join(a.own("staging-mod"), name)
	if err := os.MkdirAll(filepath.Dir(tmp), 0o755); err != nil {
		return "", err
	}
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, body)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	info, err := readModInfo(tmp)
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	return a.place1(tmp, &Source{Path: "mods/" + name}, info, false)
}
