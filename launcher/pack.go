package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const packRepo = "NTNewHorizons/NTNH"

type Release struct {
	Tag     string    `json:"tag"`
	Name    string    `json:"name"`
	Pre     bool      `json:"pre"`
	At      time.Time `json:"at"`
	Notes   string    `json:"notes"`
	Size    int64     `json:"size"`
	URL     string    `json:"-"`
	Prefix  string    `json:"-"`
	Page    string    `json:"page"`
	Version string    `json:"version"`
	Beta    bool      `json:"beta,omitempty"`
	Commit  string    `json:"-"` // a test version is a branch at some commit, not a release
}

type releaseCache struct {
	mu   sync.Mutex
	at   time.Time
	list []Release
}

// releases lists every pack version on GitHub that ships a complete package.
func (a *App) releases(ctx context.Context, force bool) ([]Release, error) {
	c := &a.rel
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.list) > 0 && (time.Since(c.at) < 10*time.Minute && !force || time.Since(c.at) < 20*time.Second) {
		return c.list, nil
	}
	var raw []struct {
		Tag    string    `json:"tag_name"`
		Name   string    `json:"name"`
		Pre    bool      `json:"prerelease"`
		Draft  bool      `json:"draft"`
		At     time.Time `json:"published_at"`
		Body   string    `json:"body"`
		HTML   string    `json:"html_url"`
		Assets []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := getJSON(ctx, "https://api.github.com/repos/"+packRepo+"/releases?per_page=30", &raw); err != nil {
		return c.list, err
	}
	c.list = nil
	for _, r := range raw {
		if r.Draft {
			continue
		}
		rel := Release{Tag: r.Tag, Name: r.Name, Pre: r.Pre, At: r.At, Notes: r.Body, Page: r.HTML, Version: r.Tag}
		// The Native and Prism packages hold identical files; the CurseForge and Modrinth
		// ones only hold links to the mods, so they are not needed.
		for _, s := range r.Assets {
			n := strings.ToLower(s.Name)
			if strings.HasSuffix(n, "-native.zip") {
				rel.URL, rel.Size, rel.Prefix = s.URL, s.Size, ""
				break
			}
			if strings.HasSuffix(n, "-mmc_prism.zip") {
				rel.URL, rel.Size, rel.Prefix = s.URL, s.Size, ".minecraft/"
			}
		}
		if rel.URL != "" {
			c.list = append(c.list, rel)
		}
	}
	c.at = time.Now()
	return c.list, nil
}

func (a *App) latest(ctx context.Context, force bool) (*Release, error) {
	l, err := a.releases(ctx, force)
	for i := range l {
		if !l[i].Pre || a.st.Settings.Prereleases {
			return &l[i], nil
		}
	}
	if err == nil {
		err = errors.New("GitHub lists no installable NTNH release")
	}
	return nil, err
}

var badPath = regexp.MustCompile(`(^|/)\.\.?(/|$)|[<>:"|?*\\\x00-\x1f]|(^|/)(?i:con|prn|aux|nul|com\d|lpt\d)(\.|/|$)`)

func safeRel(p string) bool {
	return p != "" && !strings.HasPrefix(p, "/") && !strings.HasSuffix(p, "/") && !badPath.MatchString(p)
}

func isMod(p string) bool {
	l := strings.ToLower(p)
	return strings.HasPrefix(l, "mods/") && strings.HasSuffix(l, ".jar")
}

// packSources reads where each mod of a pack version comes from.
func packSources(ctx context.Context, tag string) (map[string]*Source, error) {
	var l []*Source
	if err := retry(ctx, 3, func() error {
		return getJSON(ctx, "https://raw.githubusercontent.com/"+packRepo+"/"+tag+"/packwiz-sources.json", &l)
	}); err != nil {
		return nil, err
	}
	m := map[string]*Source{}
	for _, s := range l {
		if s != nil {
			m[s.Path] = s
		}
	}
	return m, nil
}

type op struct {
	Rel    string `json:"rel"`              // file in the game folder
	Backup string `json:"backup,omitempty"` // where the old one went, inside the undo folder
	New    bool   `json:"new"`              // a new file was put at Rel
}

type journal struct {
	Label    string             `json:"label"`
	Ops      []op               `json:"ops"`
	State    State              `json:"state"`
	Files    map[string]FileSum `json:"files,omitempty"`
	HasFiles bool               `json:"hasFiles"`
}

type change struct {
	rel    string // final place in the game folder
	staged string // new content, or empty to only remove
	remove []string
}

type updateReport struct {
	Version     string   `json:"version"`
	Fresh       bool     `json:"fresh"`
	Downloaded  int64    `json:"downloaded"`
	ModsNew     []string `json:"modsNew"`
	ModsChanged []string `json:"modsChanged"`
	ModsGone    []string `json:"modsGone"`
	StillOff    []string `json:"stillOff"`
	KeptMods    []string `json:"keptMods"`
	KeptConfig  []string `json:"keptConfig"`
	Clashes     []string `json:"clashes"`
	Added       []string `json:"added"`    // the player's own mods, untouched
	AddedOff    []string `json:"addedOff"` // the same, switched off because the settings say so
	Notes       []string `json:"notes"`
}

func (a *App) disk(rel string) string { return filepath.Join(a.game(), filepath.FromSlash(rel)) }

// place tells whether a mod is present and whether it is switched off.
func (a *App) place(rel string) (on, off bool) {
	return exists(a.disk(rel)), exists(a.disk(rel + ".disabled"))
}

// installPack installs or updates to a release, touching only what differs.
// packFile is one file of a pack version: what it should be, and how much there is to download for it.
type packFile struct {
	sum    FileSum
	packed int64
}

type needed struct{ path, dest string }

type pack struct {
	files   map[string]packFile
	sources map[string]*Source
	get     func(l []needed, add func(int64)) error
	done    func() // after everything is in place
}

func (a *App) openPack(ctx context.Context, t *Task, rel *Release) (*pack, error) {
	if rel.Commit != "" {
		return a.openTest(ctx, t, rel)
	}
	t.Stage("Reading the package list from GitHub", "", 0)
	srcs, err := packSources(ctx, rel.Tag)
	if err != nil {
		return nil, fmt.Errorf("could not read the mod list of %s: %w", rel.Tag, err)
	}
	z, err := openRemoteZip(ctx, rel.URL, rel.Size)
	if err != nil {
		return nil, fmt.Errorf("could not read the package: %w", err)
	}
	pk := &pack{files: map[string]packFile{}, sources: srcs}
	at := map[string]*zip.File{}
	lower := map[string]string{}
	for _, f := range z.r.File {
		p, ok := strings.CutPrefix(f.Name, rel.Prefix)
		if !ok || strings.HasSuffix(p, "/") || strings.HasPrefix(p, "bin/") {
			continue
		}
		if !safeRel(p) {
			return nil, fmt.Errorf("the package holds a file with an unsafe name (%q)", p)
		}
		// Windows sees White.png and white.png as one file; the later one wins, as when unzipping.
		low := strings.ToLower(p)
		if o, ok := lower[low]; ok {
			delete(pk.files, o)
		}
		lower[low], at[p] = p, f
		pk.files[p] = packFile{FileSum{f.CRC32, int64(f.UncompressedSize64)}, int64(f.CompressedSize64)}
	}
	pk.get = func(l []needed, add func(int64)) error {
		var w []wanted
		for _, n := range l {
			w = append(w, wanted{at[n.path], n.dest})
		}
		return z.extract(w, add)
	}
	return pk, nil
}

func (a *App) installPack(ctx context.Context, t *Task, rel *Release) (*updateReport, error) {
	if gameRunning(a.root) {
		return nil, errors.New("Minecraft is still running. Close it first, then try again.")
	}
	fresh := !a.installed()
	rep := &updateReport{Version: rel.Version, Fresh: fresh}
	pk, err := a.openPack(ctx, t, rel)
	if err != nil {
		return nil, err
	}
	next, srcs := pk.files, pk.sources
	newFiles := map[string]FileSum{}
	newSources := map[string]*Source{}
	slugAt := map[string]string{}
	lower := map[string]string{}
	for p, f := range next {
		lower[strings.ToLower(p)] = p
		newFiles[p] = f.sum
		if isMod(p) {
			s := srcs[p]
			if s == nil {
				s = &Source{Path: p, Source: "pack"}
			}
			slug := s.Slug()
			newSources[slug] = s
			slugAt[p] = slug
		}
	}
	if len(next) < 500 || len(newSources) < 50 {
		return nil, errors.New("the package on GitHub looks incomplete, so nothing was changed")
	}

	a.mu.Lock()
	oldSources, oldFiles, set := a.st.Sources, a.files, a.st.Settings
	overrides := map[string]*Override{}
	for k, v := range a.st.Overrides {
		overrides[k] = v
	}
	a.mu.Unlock()

	t.Stage("Comparing with what you have", "files", int64(len(next)))
	staging := a.own("staging", safeName(rel.Tag))
	var changes []change
	var need []needed
	want := func(p, target string, remove ...string) {
		st := filepath.Join(staging, filepath.FromSlash(p))
		if s, err := fileSum(st); err != nil || s != newFiles[p] {
			need = append(need, needed{p, st})
		}
		changes = append(changes, change{target, st, remove})
	}
	// Reports hold paths first and get the mods' real names at the end.
	names := map[string]string{}
	nameOf := func(p string) string {
		if on, off := a.place(p); on || off {
			if n := a.modInfo(p + suffix(!on)).Name; n != "" && !strings.Contains(n, "${") {
				names[p] = n
			}
		}
		return p
	}

	// Mods. The pack sometimes renames an entry; the same file name still means the same mod.
	if !fresh {
		oldSources = matchRenamed(oldSources, newSources, overrides)
	}
	offIDs := map[string]bool{} // what the player switched off, by the mods' own ids
	for _, s := range oldSources {
		if on, off := a.place(s.Path); !on && off {
			for _, id := range a.modInfo(s.Path + ".disabled").IDs {
				offIDs[strings.ToLower(id)] = true
			}
		}
	}
	if fresh {
		// Left over from an install that stopped partway through another version.
		for p := range a.scan() {
			if slugAt[p] == "" {
				if err := removeMod(a, p); err != nil {
					return nil, err
				}
			}
		}
	}
	var arrivals []int // changes that bring a mod this pack version did not have before
	oldPaths := map[string]bool{}
	for slug, s := range oldSources {
		oldPaths[s.Path] = true
		if newSources[slug] != nil {
			continue
		}
		p := s.Path
		if o := overrides[slug]; o != nil {
			p = o.Path
			delete(overrides, slug)
		}
		if on, off := a.place(p); on || off {
			c := change{}
			if on {
				c.remove = append(c.remove, p)
			}
			if off {
				c.remove = append(c.remove, p+".disabled")
			}
			changes = append(changes, c)
			rep.ModsGone = append(rep.ModsGone, nameOf(p))
		}
	}
	for slug, s := range newSources {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		t.Add(1)
		old := oldSources[slug]
		if old == nil {
			if on, off := a.place(s.Path); on || off {
				// Same file already added by hand.
				if sum, err := fileSum(a.disk(s.Path)); err == nil && sum == newFiles[s.Path] {
					continue
				}
				want(s.Path, s.Path+suffix(!on), present(on, off, s.Path)...)
				continue
			}
			arrivals = append(arrivals, len(changes))
			want(s.Path, s.Path)
			if !fresh {
				rep.ModsNew = append(rep.ModsNew, nameOf(s.Path))
			}
			continue
		}
		cur, ov := old.Path, overrides[slug]
		if ov != nil {
			cur = ov.Path
		}
		on, off := a.place(cur)
		disabled := !on // switched off, or deleted by hand
		if disabled && !set.KeepDisabled {
			disabled = false
		}
		if disabled {
			rep.StillOff = append(rep.StillOff, nameOf(s.Path))
		}
		target := s.Path + suffix(disabled)
		if ov != nil {
			if ov.CRC == newFiles[s.Path].CRC {
				// The pack did not touch this mod, so the player's own version stays.
				rep.KeptMods = append(rep.KeptMods, nameOf(ov.Path))
				if cu := cur + suffix(!on); cu != cur+suffix(disabled) && (on || off) {
					changes = append(changes, change{rel: cur + suffix(disabled), staged: a.disk(cu), remove: nil})
				}
				continue
			}
			delete(overrides, slug)
			want(s.Path, target, present(on, off, cur)...)
			rep.ModsChanged = append(rep.ModsChanged, nameOf(s.Path))
			continue
		}
		have := cur + suffix(!on)
		if on || off {
			sum, err := fileSum(a.disk(have))
			if err == nil && sum == newFiles[s.Path] {
				if have != target {
					changes = append(changes, change{rel: target, staged: a.disk(have)})
				} else if on && off {
					changes = append(changes, change{remove: []string{cur + ".disabled"}})
				}
				continue
			}
		}
		want(s.Path, target, present(on, off, cur)...)
		if oldFiles[old.Path] != newFiles[s.Path] {
			rep.ModsChanged = append(rep.ModsChanged, nameOf(s.Path))
		}
	}

	// Everything else: configs, scripts, resource packs.
	type probe struct {
		p   string
		sum FileSum
		err error
	}
	var plain []string
	for p := range next {
		if slugAt[p] == "" {
			plain = append(plain, p)
		}
	}
	sort.Strings(plain)
	probes := make([]probe, len(plain))
	parallel(8, len(plain), func(i int) {
		s, err := fileSum(a.disk(plain[i]))
		probes[i] = probe{plain[i], s, err}
		t.Add(1)
	})
	type merge struct{ p, staged string }
	var merges []merge
	for _, pr := range probes {
		p, n := pr.p, newFiles[pr.p]
		if pr.err != nil {
			want(p, p)
			continue
		}
		if pr.sum == n {
			continue
		}
		o, known := oldFiles[p]
		if known && o == n {
			continue // yours differs, but the pack did not change it
		}
		want(p, p, p)
		if known && pr.sum != o && set.KeepConfig {
			merges = append(merges, merge{p, filepath.Join(staging, filepath.FromSlash(p))})
		}
	}
	for p, o := range oldFiles {
		if _, ok := lower[strings.ToLower(p)]; ok || isMod(p) {
			continue
		}
		if s, err := fileSum(a.disk(p)); err == nil && s == o {
			changes = append(changes, change{remove: []string{p}})
		}
	}

	// Mods the player added are never replaced or removed. At most they are switched off, as part of the update, so
	// that undoing it brings them back.
	if !fresh && rel.Version != a.st.PackVersion {
		for _, m := range a.listMods() {
			if m.Kind != "added" || !m.On {
				continue
			}
			if !set.DropAdded {
				rep.Added = append(rep.Added, m.Name)
				continue
			}
			changes = append(changes, change{rel: m.Path + ".disabled", staged: a.disk(m.Path)})
			rep.AddedOff = append(rep.AddedOff, m.Name)
		}
	}

	if len(changes) == 0 && !fresh && rel.Version == a.st.PackVersion && rel.Commit == a.st.Commit {
		rep.Notes = append(rep.Notes, "Every file already matches.")
		rep.StillOff = nil
		return rep, nil
	}
	var total int64
	for _, w := range need {
		total += next[w.path].packed
	}
	rep.Downloaded = total
	if free := freeSpace(a.root); free > 0 && free < total*2+500<<20 {
		return nil, fmt.Errorf("not enough free space: this needs about %d MB", (total*2+500<<20)>>20)
	}
	t.Stage(map[bool]string{true: "Downloading NTNH " + rel.Version, false: "Downloading what changed"}[fresh], "bytes", total)
	if err := pk.get(need, t.Add); err != nil {
		return nil, err
	}

	if set.KeepDisabled && len(offIDs) > 0 {
		for _, i := range arrivals {
			c := &changes[i]
			if in, err := readModInfo(c.staged); err == nil {
				for _, id := range in.IDs {
					if offIDs[strings.ToLower(id)] && !strings.HasSuffix(c.rel, ".disabled") {
						c.rel += ".disabled"
						rep.StillOff = append(rep.StillOff, strings.TrimSuffix(c.rel, ".disabled"))
					}
				}
			}
		}
	}

	// Carry the player's own config tweaks into the new files.
	os.RemoveAll(a.own("review.new"))
	for _, m := range merges {
		mine, e1 := os.ReadFile(a.disk(m.p))
		base, e2 := a.pristine(m.p)
		theirs, e3 := os.ReadFile(m.staged)
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		var both []change3
		out, n := mergePick(m.p, base, mine, theirs, counted(nil, &both))
		if len(both) > 0 && m.p != vehFile { // those are compared together with the recipes inside the vehicle packs
			a.noteReview(m.p, base, mine, theirs)
		}
		if n > 0 {
			mp := filepath.Join(a.own("staging", "merged"), filepath.FromSlash(m.p))
			if err := os.MkdirAll(filepath.Dir(mp), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(mp, out, 0o644); err != nil {
				return nil, err
			}
			for i := range changes {
				if changes[i].rel == m.p {
					changes[i].staged = mp
				}
			}
			rep.KeptConfig = append(rep.KeptConfig, m.p)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Keep untouched copies of the config files, to recognise the player's own edits later.
	newPristine := a.own("pristine.new")
	os.RemoveAll(newPristine)
	for _, p := range plain {
		if !isConfigText(p) || newFiles[p].Size > 512<<10 {
			continue
		}
		from := filepath.Join(staging, filepath.FromSlash(p))
		if !exists(from) {
			if from = a.pristinePath(p); !exists(from) {
				from = a.disk(p)
				if s, err := fileSum(from); err != nil || s != newFiles[p] {
					continue
				}
			}
		}
		if err := copyFile(from, filepath.Join(newPristine, filepath.FromSlash(p))); err != nil {
			return nil, err
		}
	}

	if gameRunning(a.root) {
		return nil, errors.New("Minecraft was started during the download. Close it and press update again; the download is kept.")
	}
	t.mu.Lock()
	t.noStop = true
	t.mu.Unlock()
	t.Stage("Putting the files in place", "files", int64(len(changes)))
	label := "Update to " + rel.Version
	if fresh {
		label = ""
	}
	before := a.st.PackVersion
	err = a.commit(label, changes, t, func() {
		a.st.PackVersion, a.st.Commit, a.st.TestAt = rel.Version, rel.Commit, rel.At
		a.st.TestRef, a.st.TestName = "", ""
		if rel.Commit != "" {
			a.st.TestRef, a.st.TestName = rel.Tag, rel.Name
		}
		if fresh {
			a.st.InstalledAt = time.Now()
		}
		a.st.Sources = newSources
		a.st.Overrides = overrides
		a.files = newFiles
	})
	if err != nil {
		return nil, err
	}
	if exists(a.own("review.new")) || before != rel.Version {
		os.RemoveAll(a.own("review"))
		os.Rename(a.own("review.new"), a.own("review"))
	}
	os.RemoveAll(a.own("pristine.old"))
	os.Rename(a.own("pristine"), a.own("pristine.old"))
	if err := os.Rename(newPristine, a.own("pristine")); err != nil {
		logf("pristine: %v", err)
	}
	os.RemoveAll(a.own("staging"))
	if pk.done != nil {
		pk.done()
	}
	a.mods.reset()
	if !fresh {
		rep.Clashes = a.fixClashes()
	}
	for _, l := range [][]string{rep.ModsNew, rep.ModsChanged, rep.ModsGone, rep.StillOff, rep.KeptMods} {
		for i, p := range l {
			nameOf(p)
			if l[i] = names[p]; l[i] == "" {
				l[i] = prettyStem(p)
			}
		}
	}
	a.saveModInfo()
	if own := a.ownLists(); len(own) > 0 && slices.ContainsFunc(rep.ModsChanged, func(n string) bool {
		n = strings.ToLower(n)
		return strings.Contains(n, "hbm") || strings.Contains(n, "nuclear tech mod")
	}) {
		rep.Notes = append(rep.Notes, "HBM was updated, and you have recipes of your own for: "+strings.Join(own, ", ")+". Once the game has started with the new version, the launcher compares them with HBM's and asks you about anything that changed.")
	}
	for _, l := range [][]string{rep.ModsNew, rep.ModsChanged, rep.ModsGone, rep.StillOff, rep.KeptMods, rep.KeptConfig} {
		sort.Slice(l, func(i, j int) bool { return strings.ToLower(l[i]) < strings.ToLower(l[j]) })
	}
	return rep, nil
}

func matchRenamed(old, next map[string]*Source, over map[string]*Override) map[string]*Source {
	res := make(map[string]*Source, len(old))
	free := map[string]string{}
	for slug, s := range next {
		if old[slug] == nil {
			free[stem(s.Path)] = slug
		}
	}
	for slug, s := range old {
		if n := free[stem(s.Path)]; next[slug] == nil && n != "" && res[n] == nil {
			res[n] = s
			if o := over[slug]; o != nil {
				over[n] = o
				delete(over, slug)
			}
			continue
		}
		res[slug] = s
	}
	return res
}

func suffix(off bool) string {
	if off {
		return ".disabled"
	}
	return ""
}

func present(on, off bool, p string) (l []string) {
	if on {
		l = append(l, p)
	}
	if off {
		l = append(l, p+".disabled")
	}
	return
}

func parallel(n, count int, f func(int)) {
	var wg sync.WaitGroup
	ch := make(chan int, 64)
	for w := 0; w < n; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range ch {
				f(i)
			}
		}()
	}
	for i := 0; i < count; i++ {
		ch <- i
	}
	close(ch)
	wg.Wait()
}

// commit applies file changes so that they can be undone, or rolled back after a crash.
// With an empty label nothing is kept for undoing (first install).
func (a *App) commit(label string, changes []change, t *Task, apply func()) error {
	undo := a.own("undo.next")
	if err := os.RemoveAll(undo); err != nil {
		return err
	}
	if label == "" {
		// First install: nothing to go back to, and a retry picks up where this stopped.
		for _, c := range changes {
			if c.staged == "" {
				continue
			}
			if err := moveFile(c.staged, a.disk(c.rel)); err != nil {
				return err
			}
			if t != nil {
				t.Add(1)
			}
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		apply()
		a.st.Undo = nil
		if err := writeJSON(a.own("files.json"), a.files); err != nil {
			return err
		}
		return a.save()
	}
	a.mu.Lock()
	j := journal{Label: label, State: a.st, HasFiles: true}
	j.State.Undo = nil
	j.Files = a.files
	// Plan every step first, and write the plan down before touching anything.
	type step struct{ from, to string }
	var steps []step
	n := 0
	seen := map[string]bool{}
	for _, c := range changes {
		rm := c.remove
		if c.rel != "" && exists(a.disk(c.rel)) && a.disk(c.rel) != c.staged && !contains(rm, c.rel) {
			rm = append(append([]string{}, rm...), c.rel)
		}
		if c.staged != "" && strings.HasPrefix(c.staged, a.game()+string(filepath.Separator)) {
			// Renaming inside the game folder: undo by copying it back.
			r, _ := filepath.Rel(a.game(), c.staged)
			rm = append(append([]string{}, rm...), filepath.ToSlash(r))
			b := fmt.Sprintf("%d", n)
			n++
			for _, p := range rm[:len(rm)-1] {
				if !seen[p] && exists(a.disk(p)) {
					seen[p] = true
					bb := fmt.Sprintf("%d", n)
					n++
					j.Ops = append(j.Ops, op{Rel: p, Backup: bb})
					steps = append(steps, step{a.disk(p), filepath.Join(undo, bb)})
				}
			}
			p := rm[len(rm)-1]
			j.Ops = append(j.Ops, op{Rel: p, Backup: b}, op{Rel: c.rel, New: true})
			steps = append(steps, step{a.disk(p), "copy:" + filepath.Join(undo, b)}, step{a.disk(p), a.disk(c.rel)})
			continue
		}
		for _, p := range rm {
			if seen[p] || !exists(a.disk(p)) {
				continue
			}
			seen[p] = true
			b := fmt.Sprintf("%d", n)
			n++
			j.Ops = append(j.Ops, op{Rel: p, Backup: b})
			steps = append(steps, step{a.disk(p), filepath.Join(undo, b)})
		}
		if c.staged != "" {
			j.Ops = append(j.Ops, op{Rel: c.rel, New: true})
			steps = append(steps, step{c.staged, a.disk(c.rel)})
		}
	}
	err := writeJSON(filepath.Join(undo, "applying.json"), &j)
	a.mu.Unlock()
	if err != nil {
		return err
	}
	if t != nil {
		t.total.Store(int64(len(steps)))
	}
	for _, s := range steps {
		var err error
		if to, ok := strings.CutPrefix(s.to, "copy:"); ok {
			err = copyFile(s.from, to)
		} else {
			err = moveFile(s.from, s.to)
		}
		if err != nil {
			logf("apply %s -> %s: %v", s.from, s.to, err)
			if e := a.rollback(undo, &j); e != nil {
				return fmt.Errorf("%v (and putting the old files back failed: %v)", err, e)
			}
			return fmt.Errorf("%w Nothing was changed.", errors.New(sentence(err.Error())))
		}
		if t != nil {
			t.Add(1)
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	apply()
	a.st.Undo = &UndoInfo{label, time.Now()}
	if err := writeJSON(a.own("files.json"), a.files); err != nil {
		return err
	}
	if err := a.save(); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(undo, "applying.json"), filepath.Join(undo, "done.json")); err != nil {
		return err
	}
	if err := os.RemoveAll(a.own("undo")); err != nil {
		return err
	}
	return replaceFile(undo, a.own("undo"))
}

// rollback puts everything a journal lists back the way it was, also when only part of it ran.
func (a *App) rollback(dir string, j *journal) error {
	untouched := map[string]bool{} // the old file never left its place, so what is there is still it
	for _, o := range j.Ops {
		if !o.New && !exists(filepath.Join(dir, o.Backup)) {
			untouched[o.Rel] = true
		}
	}
	for i := len(j.Ops) - 1; i >= 0; i-- {
		o := j.Ops[i]
		if o.New {
			if !untouched[o.Rel] {
				os.Remove(a.disk(o.Rel))
			}
			if isMod(strings.TrimSuffix(o.Rel, ".disabled")) {
				// The player may have switched it on or off since.
				alt := o.Rel + ".disabled"
				if p, off := strings.CutSuffix(o.Rel, ".disabled"); off {
					alt = p
				}
				if !untouched[alt] {
					os.Remove(a.disk(alt))
				}
			}
			continue
		}
		if b := filepath.Join(dir, o.Backup); exists(b) {
			if err := moveFile(b, a.disk(o.Rel)); err != nil {
				return err
			}
		}
	}
	return os.RemoveAll(dir)
}

// recover finishes or reverts an update that was cut off. The caller holds mu.
func (a *App) recover() error {
	if a.root == "" {
		return nil
	}
	dir := a.own("undo.next")
	var j journal
	if readJSON(filepath.Join(dir, "applying.json"), &j) == nil {
		logf("an update was cut off, putting the previous files back")
		if err := a.rollback(dir, &j); err != nil {
			return err
		}
		a.st, a.files = j.State, j.Files
		if err := writeJSON(a.own("files.json"), a.files); err != nil {
			return err
		}
		return a.save()
	}
	if exists(filepath.Join(dir, "done.json")) {
		os.RemoveAll(a.own("undo"))
		return replaceFile(dir, a.own("undo"))
	}
	return nil
}

func (a *App) undo() error {
	if gameRunning(a.root) {
		return errors.New("Close Minecraft first, then undo.")
	}
	defer a.fixClashes()
	a.mu.Lock()
	defer a.mu.Unlock()
	var j journal
	if err := readJSON(filepath.Join(a.own("undo"), "done.json"), &j); err != nil {
		return errors.New("There is nothing to undo.")
	}
	keep := a.st
	if err := a.rollback(a.own("undo"), &j); err != nil {
		return err
	}
	os.RemoveAll(a.own("review"))
	a.st = j.State
	a.st.Settings, a.st.Servers, a.st.Last, a.st.Undo = keep.Settings, keep.Servers, keep.Last, nil
	a.st.WorldsOf, a.st.WorldsSeen, a.st.Low = keep.WorldsOf, keep.WorldsSeen, keep.Low
	if j.HasFiles && j.Files != nil {
		a.files = j.Files
	}
	if exists(a.own("pristine.old")) && keep.PackVersion != a.st.PackVersion {
		os.RemoveAll(a.own("pristine"))
		os.Rename(a.own("pristine.old"), a.own("pristine"))
	}
	a.mods.reset()
	if err := writeJSON(a.own("files.json"), a.files); err != nil {
		return err
	}
	return a.save()
}

func (a *App) pristinePath(p string) string {
	return filepath.Join(a.own("pristine"), filepath.FromSlash(p))
}
func (a *App) pristine(p string) ([]byte, error) { return os.ReadFile(a.pristinePath(p)) }

func isConfigText(p string) bool {
	if strings.HasPrefix(p, "config/betterquesting/") || strings.HasPrefix(p, "config/txloader/") || strings.HasPrefix(p, "resourcepacks/") {
		return false
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".cfg", ".json", ".txt", ".properties", ".ini", ".yaml", ".yml", ".toml", ".xml", ".zs", ".conf":
		return true
	}
	return false
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func safeName(s string) string {
	return regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(s, "_")
}

func dirSize(p string) (n int64) {
	filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if i, e := d.Info(); e == nil {
				n += i.Size()
			}
		}
		return nil
	})
	return
}

func jsonString(v any) string { b, _ := json.Marshal(v); return string(b) }
