package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Testing mode: a second copy of the game with a test version of the player's choice. It has its own worlds, mods and config, so the
// regular game is never at risk, and takes every file it can from the regular copy instead of downloading it.

// A test version is a branch: test/<name>, or for now also updates/<name>. The player picks one. updates/upcoming is
// the next release while it is being made, and updates/hotfix is not for testing.
const nextRef = "updates/upcoming"

var notTests = map[string]bool{"updates/hotfix": true}

type Branch struct {
	Ref    string    `json:"ref"`
	Name   string    `json:"name"`
	Desc   string    `json:"desc"`
	At     time.Time `json:"at"`
	Next   bool      `json:"next,omitempty"`
	Pack   string    `json:"pack,omitempty"` // the release the next one will become
	Commit string    `json:"-"`
}

type testCache struct {
	mu   sync.Mutex
	at   time.Time
	list []Branch
}

func (a *App) packRef() string {
	n := a.now()
	if n.commit != "" {
		return n.commit
	}
	return n.version
}

// onBeta tells whether the regular copy holds the next release instead of a finished one.
func (a *App) onBeta() bool { n := a.now(); return !n.test && n.ref == nextRef }

func shortRef(ref string) string {
	_, n, _ := strings.Cut(ref, "/")
	return n
}

var metaKey = regexp.MustCompile(`(?i)^\s*(name|title|desc|description)\s*:[ \t]*(.*)$`)

// parseMeta reads a branch's META.md: a line "name: ..." and "desc: ..." with everything that follows it.
func parseMeta(b []byte) (name, desc string) {
	var d []string
	in := false
	for _, l := range strings.Split(strings.ReplaceAll(strings.ToValidUTF8(string(b), ""), "\r\n", "\n"), "\n") {
		l = strings.TrimRight(strings.TrimPrefix(l, "\ufeff"), " \t")
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "```") || t == "---" {
			continue
		}
		if m := metaKey.FindStringSubmatch(l); m != nil {
			if k := strings.ToLower(m[1]); (k == "name" || k == "title") && name == "" {
				name = strings.TrimSpace(m[2])
				continue
			} else if k[0] == 'd' && !in {
				in, d = true, append(d, m[2])
				continue
			}
		}
		if in || name == "" || strings.TrimSpace(l) != "" {
			d = append(d, l)
		}
	}
	return clip(name, 60), clip(strings.TrimSpace(strings.Join(d, "\n")), 4000)
}

var tomlVersion = regexp.MustCompile(`(?m)^version\s*=\s*"(\d+\.\d+\.\d+)"`)

// nextVersion is what the coming release will be called: what the branch says, or one step up from the newest release.
func nextVersion(toml []byte, last string) string {
	v := ""
	if m := tomlVersion.FindSubmatch(toml); m != nil {
		v = string(m[1])
	}
	if last == "" || v != "" && v != last && newer(v, last) {
		return v
	}
	var x, y, z int
	if n, _ := fmt.Sscanf(last, "%d.%d.%d", &x, &y, &z); n < 2 {
		return v
	}
	return fmt.Sprintf("%d.%d.0", x, y+1)
}

// branches lists what can be tested: the next release first, then test/ and updates/, each newest first.
func (a *App) branches(ctx context.Context, force bool) ([]Branch, error) {
	c := &a.tests
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.list) > 0 && (time.Since(c.at) < 3*time.Minute && !force || time.Since(c.at) < 10*time.Second) {
		return c.list, nil
	}
	all, err := gitBranches(ctx, "test/", "updates/")
	if err != nil {
		return nil, err
	}
	var ids []string
	seen := map[string]bool{}
	for n, id := range all {
		if notTests[n] || strings.HasPrefix(n, "updates/") && all["test/"+shortRef(n)] != "" {
			delete(all, n) // hotfix, or moved to test/ already
		} else if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, errors.New("There is no test version on GitHub right now.")
	}
	o, err := gitFetch(ctx, ids, []string{"deepen 1", "filter tree:0"}, "", nil)
	if err != nil {
		return nil, err
	}
	var tops []string // the top folder of each
	for _, id := range ids {
		if o[id] != nil && o[id].kind == "commit" {
			if t := parseCommit(o[id].data).tree; !seen[t] {
				seen[t] = true
				tops = append(tops, t)
			}
		}
	}
	trees, err := gitFetch(ctx, tops, []string{"filter tree:0"}, "", nil)
	if err != nil {
		return nil, err
	}
	type more struct{ meta, toml string }
	extra := map[string]more{}
	var l []Branch
	var blobs []string
	blob := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			blobs = append(blobs, id)
		}
	}
	for n, id := range all {
		if o[id] == nil || o[id].kind != "commit" {
			continue
		}
		cm := parseCommit(o[id].data)
		root := gitRoot(trees[cm.tree])
		if root["packwiz-sources.json"] == "" {
			continue // from before the pack listed its mods: it cannot be put together from here
		}
		x := more{meta: root["META.md"]}
		if n == nextRef {
			x.toml = root["pack.toml"]
		}
		blob(x.meta)
		blob(x.toml)
		extra[n] = x
		l = append(l, Branch{Ref: n, Name: clip(human(shortRef(n)), 60), At: cm.at, Commit: id, Next: n == nextRef})
	}
	text := map[string]*gitObject{}
	if len(blobs) > 0 {
		if text, err = gitFetch(ctx, blobs, nil, "", nil); err != nil {
			return nil, err
		}
	}
	data := func(id string) []byte {
		if text[id] == nil {
			return nil
		}
		return text[id].data
	}
	for i := range l {
		b := &l[i]
		x := extra[b.Ref]
		if x.meta != "" {
			n, d := parseMeta(data(x.meta))
			if n != "" {
				b.Name = n
			}
			b.Desc = d
		}
		if b.Next {
			b.Name = "Upcoming beta" // without the list of releases there is no telling its number
			if r, err := a.latest(ctx, false); err == nil {
				if b.Pack = nextVersion(data(x.toml), r.Tag); b.Pack != "" {
					b.Name = b.Pack + " beta"
				}
			}
		}
	}
	rank := func(b Branch) int {
		switch {
		case b.Next:
			return 0
		case strings.HasPrefix(b.Ref, "test/"):
			return 1
		}
		return 2
	}
	sort.Slice(l, func(i, j int) bool {
		if x, y := rank(l[i]), rank(l[j]); x != y {
			return x < y
		}
		return l[i].At.After(l[j].At)
	})
	c.list, c.at = l, time.Now()
	return l, nil
}

// testRef is the branch in the testing copy. The first launchers with a testing mode did not write it down.
func (a *App) testRef() string {
	n := a.now()
	if n.ref == "" && n.version != "" {
		v, _, _ := strings.Cut(n.version, " ")
		return "updates/" + v
	}
	return n.ref
}

func (a *App) branch(ctx context.Context, ref string, force bool) (*Release, error) {
	l, err := a.branches(ctx, force)
	if err != nil {
		return nil, err
	}
	for _, want := range []string{ref, "test/" + shortRef(ref)} { // updates/x may have become test/x
		for _, b := range l {
			if b.Ref == want {
				v := clip(shortRef(b.Ref), 40)
				if b.Next {
					v = b.Name
				}
				return &Release{Tag: b.Ref, Name: b.Name, At: b.At, Commit: b.Commit, Version: v + " " + b.Commit[:7]}, nil
			}
		}
	}
	return nil, errors.New("GitHub no longer has " + ref + ". Pick another version in Testing settings.")
}

// latestTest is the newest state of the branch in use.
func (a *App) latestTest(ctx context.Context, force bool) (*Release, error) {
	ref := a.testRef()
	if ref == "" {
		return nil, errors.New("Pick a test version first.")
	}
	return a.branch(ctx, ref, force)
}

// What is in the repository but not in the game. The rest matches the released packages file for file.
var notGame = regexp.MustCompile(`^(\.git[^/]*(/.*)?|\.packwizignore|(dev|server)/.*|CHANGELOG\.md|LICENSE|META\.md|Mary-TTS\.zip|MOD_UPDATE_CHANGELOG\.md|README\.md|build-packwiz\.sh|index\.toml|oauthprofiles\.json|pack\.toml|packwiz|packwiz-sources\.json|.*\.pw\.toml)$`)

// Files kept in GitHub's large file storage are stubs in the repository.
var bigFile = regexp.MustCompile(`^mods/HBM-[^/]*\.jar$`)

var bigStub = regexp.MustCompile(`^version https://git-lfs\S*\s(?s:.*)\boid sha256:([0-9a-f]{64})\s`)

// bigSource says where to get a file that is kept there. stub is what the repository has in its place. The list of the
// mods is only used when it is about this very file, since a test version can have a newer one than the list.
func bigSource(commit, p string, stub []byte, listed *Source) *Source {
	m := bigStub.FindSubmatch(stub)
	if m == nil {
		return listed
	}
	sum := string(m[1])
	if listed != nil && strings.EqualFold(listed.SHA256, sum) && hostAllowed(listed.URL) {
		return listed
	}
	s := &Source{Path: p, Side: "both"}
	if listed != nil {
		*s = *listed
	}
	s.SHA256, s.URL = sum, "https://media.githubusercontent.com/media/"+packRepo+"/"+commit+"/"+(&url.URL{Path: p}).EscapedPath()
	return s
}

type gitFile struct {
	ID  string  `json:"id"`
	Sum FileSum `json:"sum"`
}

func fileID(p string) (id string, s FileSum, err error) {
	f, err := os.Open(p)
	if err != nil {
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return
	}
	h, c := gitHash("blob", st.Size()), crc32.NewIEEE()
	n, err := io.Copy(io.MultiWriter(h, c), f)
	return hex.EncodeToString(h.Sum(nil)), FileSum{c.Sum32(), n}, err
}

func (a *App) openTest(ctx context.Context, t *Task, rel *Release) (*pack, error) {
	t.Stage("Reading the file list of "+rel.Name, "", 0)
	o, err := gitFetch(ctx, []string{rel.Commit}, []string{"deepen 1", "filter blob:none"}, "", nil)
	if err != nil {
		return nil, err
	}
	if o[rel.Commit] == nil {
		return nil, errors.New("GitHub did not send that test version; try again")
	}
	tree := map[string]string{}
	if err := gitFiles(o, parseCommit(o[rel.Commit].data).tree, "", tree); err != nil {
		return nil, err
	}
	dir := a.own("got")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	store := func(id string) string { return filepath.Join(dir, id) }
	src := tree["packwiz-sources.json"]
	if src == "" {
		return nil, errors.New("this test version has no list of its mods, so nothing was changed")
	}
	if _, err := gitFetch(ctx, []string{src}, nil, dir, nil); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(store(src))
	if err != nil {
		return nil, err
	}
	var l []*Source
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, fmt.Errorf("could not read the mod list of %s: %w", rel.Name, err)
	}
	pk := &pack{files: map[string]packFile{}, sources: map[string]*Source{}}
	for _, s := range l {
		if s != nil {
			pk.sources[s.Path] = s
		}
	}
	old := map[string]gitFile{}
	readJSON(a.own("git.json"), &old)

	want := map[string]string{} // path -> id
	lower := map[string]string{}
	var paths []string
	for p, id := range tree {
		if notGame.MatchString(p) {
			continue
		}
		if !safeRel(p) {
			return nil, fmt.Errorf("the test version holds a file with an unsafe name (%q)", p)
		}
		low := strings.ToLower(p)
		if o, ok := lower[low]; ok {
			if o > p { // the same choice every time
				continue
			}
			delete(want, o)
		}
		lower[low], want[p] = p, id
	}
	var stubs []string
	for p, id := range want {
		paths = append(paths, p)
		if bigFile.MatchString(p) {
			stubs = append(stubs, id)
		}
	}
	if len(stubs) > 0 {
		if _, err := gitFetch(ctx, stubs, nil, dir, nil); err != nil {
			return nil, err
		}
	}
	bigs := map[string]*Source{}
	for _, p := range paths {
		if bigFile.MatchString(p) {
			b, _ := os.ReadFile(store(want[p]))
			if s := bigSource(rel.Commit, p, b, pk.sources[p]); s != nil {
				bigs[p] = s
			}
		}
	}

	// Look for each new file on this computer first: here, then in the regular copy.
	t.Stage("Looking for files you already have", "files", int64(len(paths)))
	var mu sync.Mutex
	now, from, missing := map[string]gitFile{}, map[string]string{}, []string{}
	local := func(p string) (l []string) {
		for _, test := range []bool{a.test, false} {
			g := filepath.Join(a.gameOf(test), filepath.FromSlash(p))
			l = append(l, g)
			if isMod(p) {
				l = append(l, g+".disabled")
			} else {
				l = append(l, filepath.Join(a.ownOf(test, "pristine"), filepath.FromSlash(p)))
			}
		}
		return
	}
	find := func(p string) (FileSum, string, bool) {
		id := want[p]
		if bigFile.MatchString(p) {
			s := bigs[p]
			if s == nil {
				return FileSum{}, "", false
			}
			for _, x := range append([]string{store(id + ".big")}, local(p)...) {
				if h, err := hashFile(x, sha256.New()); err == nil && strings.EqualFold(h, s.SHA256) {
					sum, err := fileSum(x)
					return sum, x, err == nil
				}
			}
			return FileSum{}, "", false
		}
		for _, x := range append([]string{store(id)}, local(p)...) {
			if got, sum, err := fileID(x); err == nil && got == id {
				return sum, x, true
			}
		}
		return FileSum{}, "", false
	}
	parallel(8, len(paths), func(i int) {
		defer t.Add(1)
		p := paths[i]
		if o, ok := old[p]; ok && o.ID == want[p] {
			mu.Lock()
			now[p] = o
			mu.Unlock()
			return
		}
		if ctx.Err() != nil {
			return
		}
		sum, x, ok := find(p)
		mu.Lock()
		defer mu.Unlock()
		if !ok {
			missing = append(missing, p)
			return
		}
		now[p], from[p] = gitFile{want[p], sum}, x
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// bring downloads files and notes what they turned out to be. What arrived is kept when it stops halfway.
	bring := func(l []string, add func(int64)) error {
		var small, mods []string
		seen := map[string]bool{}
		for _, p := range l {
			id := want[p]
			switch {
			case bigFile.MatchString(p):
				s := bigs[p]
				if s == nil {
					return errors.New("no download is known for " + prettyStem(p))
				}
				if err := download(ctx, s.URL, store(id+".big"), add); err != nil {
					return err
				}
			case seen[id]:
			case isMod(p):
				mods = append(mods, id)
			default:
				small = append(small, id)
			}
			seen[id] = true
		}
		for _, g := range []struct {
			ids []string
			n   int
		}{{small, 400}, {mods, 6}} {
			for len(g.ids) > 0 {
				n := min(g.n, len(g.ids))
				if err := retry(ctx, 3, func() error { _, err := gitFetch(ctx, g.ids[:n], nil, dir, add); return err }); err != nil {
					return err
				}
				g.ids = g.ids[n:]
			}
		}
		for _, p := range l {
			sum, x, ok := find(p)
			if !ok {
				return errors.New(filepath.Base(p) + " did not arrive in one piece; try again")
			}
			now[p], from[p] = gitFile{want[p], sum}, x
		}
		return nil
	}
	if len(missing) > 0 {
		t.Stage(fmt.Sprintf("Downloading %d new files", len(missing)), "bytes", 0)
		if err := bring(missing, t.Add); err != nil {
			return nil, err
		}
	}
	for p, g := range now {
		pk.files[p] = packFile{sum: g.Sum}
	}
	pk.get = func(l []needed, add func(int64)) error {
		var again []string
		for _, n := range l {
			if from[n.path] == "" { // known from last time, but no longer what is in the folder
				if _, x, ok := find(n.path); ok {
					from[n.path] = x
				} else {
					again = append(again, n.path)
				}
			}
		}
		if len(again) > 0 {
			if err := bring(again, add); err != nil {
				return err
			}
		}
		t.Stage("Copying files", "files", int64(len(l)))
		var first error
		parallel(6, len(l), func(i int) {
			err := ctx.Err()
			if err == nil {
				err = copyFile(from[l[i].path], l[i].dest)
			}
			mu.Lock()
			if first == nil {
				first = err
			}
			mu.Unlock()
			t.Add(1)
		})
		return first
	}
	pk.done = func() {
		if err := writeJSON(a.own("git.json"), now); err != nil {
			logf("git.json: %v", err)
		}
		os.RemoveAll(dir)
	}
	return pk, nil
}

// freshTest brings the testing copy up to the newest test version before it is played.
func (a *App) freshTest(ctx context.Context, t *Task) (*updateReport, error) {
	t.Stage("Looking for a newer test version", "", 0)
	c, stop := context.WithTimeout(ctx, 12*time.Second)
	rel, err := a.latestTest(c, false)
	stop()
	if err != nil || rel.Commit == a.st.Commit {
		return nil, err
	}
	rep, err := a.installPack(ctx, t, rel)
	t.mu.Lock()
	t.noStop = false
	t.mu.Unlock()
	return rep, err
}

func (a *App) haveTest() bool {
	var s State
	return readJSON(a.ownOf(true, "state.json"), &s) == nil && s.PackVersion != ""
}

func (a *App) switchCopy(test bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.useCopy(test); err != nil {
		return err
	}
	return a.save()
}

// Carried over once, so the testing copy starts with the player's own controls, graphics and server list.
var carried = append([]string{"options.txt", "optionsof.txt", "servers.dat"}, graphicsFiles...)

// useBranch puts a branch into the testing copy. The first time that makes the copy.
func (a *App) useBranch(ctx context.Context, t *Task, ref string) (any, error) {
	if !a.test {
		return nil, errors.New("Turn on testing mode first.")
	}
	if gameRunning(a.root) {
		return nil, errors.New("Close Minecraft first, then switch.")
	}
	t.Stage("Looking up "+ref, "", 0)
	rel, err := a.branch(ctx, ref, true)
	if err != nil {
		return nil, err
	}
	first := a.st.PackVersion == ""
	if first {
		g := a.gameOf(false)
		if free, need := freeSpace(a.root), dirSize(filepath.Join(g, "mods"))+dirSize(filepath.Join(g, "config"))+1<<30; free > 0 && free < need {
			return nil, fmt.Errorf("not enough free space: the testing copy needs about %d MB", need>>20)
		}
	} else if err := a.sortWorlds(); err != nil {
		return nil, err
	}
	if _, err := a.installPack(ctx, t, rel); err != nil {
		return nil, err
	}
	if first {
		for _, f := range carried {
			if from := filepath.Join(a.gameOf(false), filepath.FromSlash(f)); exists(from) {
				if e := copyFile(from, a.disk(f)); e != nil {
					logf("carry %s: %v", f, e)
				}
			}
		}
		a.mu.Lock()
		a.st.Servers = append(a.st.Servers, a.main.Servers...)
		a.mu.Unlock()
	}
	a.mu.Lock()
	err = a.save()
	a.mu.Unlock()
	if err == nil {
		err = a.sortWorlds()
	}
	return map[string]any{"name": rel.Name, "version": rel.Version}, err
}

var notInName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func worldsName(ref string) string { return "of-" + notInName.ReplaceAllString(shortRef(ref), "_") }

// Before 1.9.1 the launcher went from primordium to the next test version by itself and took its worlds along. The game
// refuses them there, so they go back, once.
func fromPrimordium(level []byte) bool {
	z, err := gzip.NewReader(bytes.NewReader(level))
	if err != nil {
		return false
	}
	b, _ := io.ReadAll(io.LimitReader(z, 64<<20))
	return bytes.Contains(b, []byte("primordium:"))
}

// sortWorlds gives every branch worlds of its own, because a world from one can lose blocks in another. The worlds of
// the branches that are not in use wait next to the bookkeeping.
func (a *App) sortWorlds() error {
	now, saves := worldsName(a.testRef()), a.disk("saves")
	move := func(from, to string) error {
		l, _ := os.ReadDir(from)
		for _, e := range l {
			p := filepath.Join(to, e.Name())
			for i := 2; exists(p); i++ {
				p = filepath.Join(to, fmt.Sprintf("%s (%d)", e.Name(), i))
			}
			if err := moveFile(filepath.Join(from, e.Name()), p); err != nil {
				return fmt.Errorf("could not move the world %q: %w", e.Name(), err)
			}
		}
		return nil
	}
	if was := a.st.WorldsOf; was != now {
		if was != "" {
			if err := move(saves, a.own("worlds", was)); err != nil {
				return err
			}
		}
		a.mu.Lock()
		if was != "" && a.st.Last != nil && a.st.Last.Kind == "world" {
			a.st.Last = nil
		}
		a.st.WorldsOf = now
		err := a.save()
		a.mu.Unlock()
		if err != nil {
			return err
		}
	}
	if !a.st.WorldsSeen {
		if now != "of-primordium" {
			l, _ := os.ReadDir(saves)
			for _, e := range l {
				if b, err := os.ReadFile(filepath.Join(saves, e.Name(), "level.dat")); err != nil || !fromPrimordium(b) {
					continue
				}
				to := a.own("worlds", "of-primordium", e.Name())
				for i := 2; exists(to); i++ {
					to = a.own("worlds", "of-primordium", fmt.Sprintf("%s (%d)", e.Name(), i))
				}
				if err := moveFile(filepath.Join(saves, e.Name()), to); err != nil {
					return err
				}
				logf("%s went back to primordium", e.Name())
			}
		}
		a.mu.Lock()
		a.st.WorldsSeen = true
		if a.st.Last != nil && a.st.Last.Kind == "world" && !exists(filepath.Join(saves, a.st.Last.ID)) {
			a.st.Last = nil
		}
		err := a.save()
		a.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return move(a.own("worlds", now), saves) // also finishes one that stopped halfway
}

func (a *App) testInfo() any {
	out := map[string]any{"have": a.haveTest(), "worlds": []World{}}
	if a.test {
		out["worlds"] = worldsIn(filepath.Join(a.gameOf(false), "saves"))
	} else if out["have"] == true {
		n := len(worldsIn(filepath.Join(a.gameOf(true), "saves")))
		l, _ := os.ReadDir(a.ownOf(true, "worlds"))
		for _, e := range l {
			n += len(worldsIn(a.ownOf(true, "worlds", e.Name())))
		}
		out["count"] = n
	}
	return out
}

// copyWorld puts a copy of a world from the regular game into the testing one. The original is only read.
func (a *App) copyWorld(ctx context.Context, t *Task, id string) (any, error) {
	if !a.test {
		return nil, errors.New("Turn on testing mode first.")
	}
	from := filepath.Join(a.gameOf(false), "saves", id)
	if !safeRel("saves/"+id) || strings.ContainsAny(id, `/\`) || !exists(filepath.Join(from, "level.dat")) {
		return nil, errors.New("That world is gone.")
	}
	if gameRunning(a.root) {
		return nil, errors.New("Close Minecraft first, so the world is copied in one piece.")
	}
	size := dirSize(from)
	if free := freeSpace(a.root); free > 0 && free < size+500<<20 {
		return nil, fmt.Errorf("not enough free space: this world is %d MB", size>>20)
	}
	name := id
	for i := 2; exists(a.disk("saves/" + name)); i++ {
		name = fmt.Sprintf("%s (%d)", id, i)
	}
	t.Stage("Copying "+id, "bytes", size)
	tmp := a.own("staging-world")
	os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r, _ := filepath.Rel(from, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(tmp, r), 0o755)
		}
		if !d.Type().IsRegular() || r == "session.lock" {
			return nil
		}
		if st, err := d.Info(); err == nil {
			t.Add(st.Size())
		}
		return copyFile(p, filepath.Join(tmp, r))
	})
	if err != nil {
		return nil, err
	}
	return map[string]string{"name": name}, moveFile(tmp, a.disk("saves/"+name))
}

func (a *App) dropTest(t *Task) error {
	if a.test {
		return errors.New("Turn off testing mode first.")
	}
	if gameRunning(a.root) {
		return errors.New("Close Minecraft first.")
	}
	t.Stage("Deleting the testing copy", "", 0)
	if err := os.RemoveAll(a.ownOf(true)); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Dir(a.gameOf(true)))
}
