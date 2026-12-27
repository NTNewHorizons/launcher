package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// When an update changes something that the player changed too, the player decides: put the two together, pick piece by
// piece, or stay with their own. There are two ways this comes up:
//   - A file of the pack. The update has put the two together already, and what it started from is kept in "review".
//   - HBM's own recipe lists. HBM uses the player's list as a whole, and writes its own beside it with a _ in front. What
//     that one said when the player's was made is kept in "bases", so a new one shows.

//   - Vehicle recipes. They are inside the vehicle packs, so what the pack said about the ones the player changed is kept.

// vehReview stands for all vehicle recipes at once: "pack:thing" -> what it is made from.
const vehReview = "vehicles.json"

type vehShape struct {
	Common map[string][]string            `json:"common"`
	Extra  map[string]map[string][]string `json:"extra"`
}

func numbered(l [][]string) map[string][]string {
	m := map[string][]string{}
	for i, x := range l {
		m[strconv.Itoa(i)] = append([]string{}, x...)
	}
	return m
}

func unnumbered(m map[string][]string, n int) [][]string {
	l := make([][]string, n)
	for i := range l {
		l[i] = append([]string{}, m[strconv.Itoa(i)]...)
	}
	return l
}

func (it *vehItem) shape() vehShape {
	s := vehShape{numbered(it.Common), map[string]map[string][]string{}}
	for _, v := range it.Variants {
		s.Extra["_"+v.Sub] = numbered(v.Extra)
	}
	return s
}

// vehicleReview compares the recipes the player changed with what the packs say now. It is nil when nothing is changed.
func (a *App) vehicleReview() (*review, error) {
	mine, packs, err := a.vehEdits()
	if err != nil || len(mine) == 0 {
		if err == nil {
			os.Remove(a.basePath(vehReview))
		}
		return nil, err
	}
	kept := map[string]vehShape{}
	readJSON(a.basePath(vehReview), &kept)
	was, own, now := map[string]vehShape{}, map[string]vehShape{}, map[string]vehShape{}
	for _, raw := range a.vehiclePacks() {
		def, it := raw.laid(packs[raw.Pack][raw.Sys]), raw.laid(mine[raw.Pack][raw.Sys])
		if it.sameRecipe(def) {
			continue
		}
		k := raw.Pack + ":" + raw.Sys
		own[k], now[k] = it.shape(), def.shape()
		if b, ok := kept[k]; ok {
			was[k] = b
		} else {
			was[k] = now[k]
		}
	}
	if len(own) == 0 { // the packs may only be switched off for now
		return nil, nil
	}
	for k, b := range kept {
		if p, s, _ := strings.Cut(k, ":"); was[k].Common == nil && mine[p][s] != nil {
			was[k], own[k], now[k] = b, b, b // nothing to compare with today
		}
	}
	r := &review{Path: vehReview, base: []byte(rawJSON(was, "")), mine: []byte(rawJSON(own, "")), theirs: []byte(rawJSON(now, ""))}
	if b, _ := os.ReadFile(a.basePath(vehReview)); !sameValueJSON(b, r.base) {
		if err := a.keepBase(vehReview, r.base); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (a *App) decideVehicles(r *review, out []byte) error {
	var to, own map[string]vehShape
	if json.Unmarshal(out, &to) != nil || json.Unmarshal(r.mine, &own) != nil {
		return errors.New("That is not complete, so nothing was saved.")
	}
	for _, it := range a.vehiclePacks() {
		k := it.Pack + ":" + it.Sys
		n, ok := to[k]
		if !ok || reflect.DeepEqual(n, own[k]) {
			continue
		}
		extra := map[string][][]string{}
		for _, v := range it.Variants {
			extra[v.Sub] = unnumbered(n.Extra["_"+v.Sub], len(v.Extra))
		}
		if err := a.vehicleSet(it.Pack, it.Sys, unnumbered(n.Common, len(it.Common)), extra); err != nil {
			return fmt.Errorf("%s: %w", it.Name, err)
		}
	}
	return a.keepBase(vehReview, r.theirs)
}

// vehicleWords turns the changes into something to read.
func (a *App) vehicleWords(r *review) {
	names := map[string]*vehItem{}
	for _, it := range a.vehiclePacks() {
		names[it.Pack+":"+it.Sys] = it
	}
	n := a.names()
	for i := range r.Changes {
		c := &r.Changes[i]
		w := strings.Split(c.Where, "\x1f") // "", thing, common or extra, version, number
		if it := names[w[1]]; it != nil {
			c.Where = it.Name
			for _, v := range it.Variants {
				if len(w) > 4 && w[2] == "extra" && w[3] == "_"+v.Sub {
					c.Where = v.Name
				}
			}
		}
		for _, x := range []**string{&c.Was, &c.Mine, &c.New} {
			if *x == nil {
				continue
			}
			s, many := **x, []string{}
			if l, ok := parseJSON([]byte(s)).([]any); ok {
				for _, y := range l {
					many = append(many, n.quantity(fmt.Sprint(y)))
				}
			} else {
				json.Unmarshal([]byte(s), &s)
				many = append(many, n.quantity(s))
			}
			s = strings.Join(many, ", ")
			*x = &s
		}
	}
}

type review struct {
	Path    string            `json:"path"`
	Title   string            `json:"title"`
	HBM     bool              `json:"hbm"`
	Sum     string            `json:"sum"` // of everything it was made from
	Changes []change3         `json:"changes"`
	Names   map[string]string `json:"names"`

	base, mine, theirs []byte
}

var reviewMu sync.Mutex
var reviewCache = map[string]bool{} // twin with its file times -> something to decide

func (a *App) basePath(p string) string { return filepath.Join(a.own("bases"), filepath.FromSlash(p)) }

func stamp(files ...string) string {
	s := ""
	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			s += fmt.Sprint(f, st.Size(), st.ModTime().UnixNano(), " ")
		}
	}
	return s
}

// twins lists HBM's files that the player has a version of, and looks after what is kept about them.
func (a *App) twins() (out []string) {
	have := map[string]bool{}
	for _, dir := range []string{"config/hbmRecipes", "config/hbmConfig"} {
		l, _ := os.ReadDir(a.disk(dir))
		for _, e := range l {
			p := dir + "/" + e.Name()
			if e.IsDir() || !strings.HasPrefix(e.Name(), "hbm") || !strings.HasSuffix(e.Name(), ".json") || !exists(a.disk(dir+"/_"+e.Name())) || exists(a.pristinePath(p)) {
				continue
			}
			have[p] = true
			out = append(out, p)
			if !exists(a.basePath(p)) {
				if b, err := os.ReadFile(a.disk(dir + "/_" + e.Name())); err == nil && parseJSON(b) != nil {
					a.keepBase(p, b)
				}
			}
		}
		old, _ := os.ReadDir(a.basePath(dir))
		for _, e := range old {
			if !have[dir+"/"+e.Name()] {
				os.Remove(a.basePath(dir + "/" + e.Name()))
			}
		}
	}
	return
}

// ownLists names the HBM recipe lists that the player changed.
func (a *App) ownLists() (out []string) {
	reviewMu.Lock()
	defer reviewMu.Unlock()
	for _, p := range a.twins() {
		if isRecipes(p) {
			f := &confFile{Path: p, Name: strings.TrimPrefix(p, "config/")}
			a.titleHBM(f)
			out = append(out, f.Title)
		}
	}
	return
}

func (a *App) keepBase(p string, b []byte) error {
	t := a.basePath(p)
	if err := os.MkdirAll(filepath.Dir(t), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(t+".new", b, 0o644); err != nil {
		return err
	}
	return replaceFile(t+".new", t)
}

func (a *App) twinReview(p string) *review {
	_, ex := recipePaths(p)
	r := &review{Path: p, HBM: true}
	var e1, e2, e3 error
	r.base, e1 = os.ReadFile(a.basePath(p))
	r.mine, e2 = os.ReadFile(a.disk(p))
	r.theirs, e3 = os.ReadFile(a.disk(ex))
	if e1 != nil || e2 != nil || e3 != nil || parseJSON(r.mine) == nil || parseJSON(r.theirs) == nil {
		return nil
	}
	return r
}

func (a *App) packReview(p string) *review {
	r := &review{Path: p}
	var err [3]error
	r.base, err[0] = os.ReadFile(a.own("review", "base", filepath.FromSlash(p)))
	r.mine, err[1] = os.ReadFile(a.own("review", "mine", filepath.FromSlash(p)))
	r.theirs, err[2] = os.ReadFile(a.own("review", "theirs", filepath.FromSlash(p)))
	if err[0] != nil || err[1] != nil || err[2] != nil || !exists(a.disk(p)) {
		return nil
	}
	return r
}

func (r *review) merge(take map[int]bool, list *[]change3) []byte {
	out, _ := mergePick(r.Path, r.base, r.mine, r.theirs, counted(take, list))
	return out
}

func (r *review) sum() string {
	return fmt.Sprintf("%08x", crc32.ChecksumIEEE(bytes.Join([][]byte{r.base, r.mine, r.theirs}, []byte{0})))
}

func (a *App) packReviews() (out []string) {
	root := a.own("review", "mine")
	filepath.WalkDir(root, func(f string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			r, _ := filepath.Rel(root, f)
			out = append(out, filepath.ToSlash(r))
		}
		return nil
	})
	return
}

// reviewSign says in short what there is to decide. It is asked all the time, so files are only read when they changed.
func (a *App) reviewSign() string {
	reviewMu.Lock()
	defer reviewMu.Unlock()
	var l []string
	next := map[string]bool{}
	for _, p := range a.twins() {
		_, ex := recipePaths(p)
		k := stamp(a.basePath(p), a.disk(p), a.disk(ex))
		open, ok := reviewCache[k]
		if !ok {
			if r := a.twinReview(p); r != nil && !sameConfig(p, r.base, r.theirs) {
				var c []change3
				r.merge(nil, &c)
				if open = len(c) > 0; !open {
					a.keepBase(p, r.theirs) // HBM's change is one the player already has
				}
			}
		}
		next[k] = open
		if open {
			l = append(l, p+stamp(a.disk(ex)))
		}
	}
	if k := stamp(a.disk(vehFile), a.pristinePath(vehFile), a.basePath(vehReview), a.disk("mods"), a.disk("mods/1.7.10")); exists(a.disk(vehFile)) {
		open, ok := reviewCache[k]
		if !ok {
			if r, err := a.vehicleReview(); err == nil && r != nil && !sameConfig(vehReview, r.base, r.theirs) {
				var c []change3
				r.merge(nil, &c)
				if open = len(c) > 0; !open {
					a.keepBase(vehReview, r.theirs)
				}
			}
		}
		next[k] = open
		if open {
			l = append(l, vehReview+stamp(a.disk("mods"), a.disk("mods/1.7.10"), a.pristinePath(vehFile)))
		}
	}
	reviewCache = next
	for _, p := range a.packReviews() {
		l = append(l, p+stamp(a.own("review", "mine", filepath.FromSlash(p))))
	}
	if l == nil {
		return ""
	}
	return fmt.Sprintf("%d-%08x", len(l), crc32.ChecksumIEEE([]byte(strings.Join(l, "\n"))))
}

func (a *App) reviews() []*review {
	reviewMu.Lock()
	defer reviewMu.Unlock()
	out := []*review{}
	var all []*review
	for _, p := range a.packReviews() {
		all = append(all, a.packReview(p))
	}
	for _, p := range a.twins() {
		if r := a.twinReview(p); r != nil && !sameConfig(p, r.base, r.theirs) {
			all = append(all, r)
		}
	}
	if r, err := a.vehicleReview(); err == nil {
		all = append(all, r)
	}
	for _, r := range all {
		if r == nil {
			continue
		}
		r.merge(nil, &r.Changes)
		if len(r.Changes) == 0 {
			continue
		}
		f := &confFile{Path: r.Path, Name: strings.TrimPrefix(r.Path, "config/")}
		a.titleHBM(f)
		r.Title, r.Sum, r.Names = f.Title, r.sum(), map[string]string{}
		if r.Path == vehReview {
			r.Title = "Vehicle recipes"
			a.vehicleWords(r)
			out = append(out, r)
			continue
		}
		if isRecipes(r.Path) {
			for _, c := range r.Changes {
				for _, x := range []*string{c.Was, c.Mine, c.New} {
					if x != nil {
						a.names().inText([]byte(*x), r.Names)
					}
				}
			}
		}
		for i := range r.Changes {
			c := &r.Changes[i]
			if isRecipes(r.Path) {
				c.Where = ""
				for _, x := range []**string{&c.Was, &c.Mine, &c.New} {
					if *x != nil {
						s := string(markNums([]byte(**x)))
						*x = &s
					}
				}
			} else {
				w := strings.Split(strings.ReplaceAll(c.Where, "\x1f", "/"), "/")
				n := path.Base(strings.Join(w, "/"))
				if len(n) > 2 && n[1] == ':' {
					n = n[2:]
				}
				c.Where = human(strings.Trim(n, `"`))
			}
		}
		out = append(out, r)
	}
	return out
}

// decide settles one review. how is merge, pick or mine.
func (a *App) decide(p, sum, how string, take map[int]bool) error {
	reviewMu.Lock()
	defer reviewMu.Unlock()
	if p == vehReview {
		r, err := a.vehicleReview()
		if err != nil {
			return err
		}
		if r == nil || r.sum() != sum {
			return errors.New("Something changed in the meantime. Look at it again.")
		}
		if how == "mine" {
			return a.keepBase(vehReview, r.theirs)
		}
		if how != "pick" {
			take = nil
		}
		return a.decideVehicles(r, r.merge(take, nil))
	}
	r := a.packReview(p)
	if r == nil && slices.Contains(a.twins(), p) {
		r = a.twinReview(p)
	}
	if r == nil || r.sum() != sum {
		return errors.New("The file changed in the meantime. Look at it again.")
	}
	cur, err := os.ReadFile(a.disk(p))
	if err != nil {
		return err
	}
	var out []byte
	switch {
	case how == "mine":
		out = r.mine
	case how == "merge" && r.HBM:
		out = r.merge(nil, nil)
	case how == "merge": // that is how the update left it
		out = cur
	case how == "pick" && r.HBM:
		out = r.merge(take, nil)
	case how == "pick":
		// Only the settings in question, so that anything done since stays.
		var list []change3
		m := r.merge(take, &list)
		set := map[string]string{}
		keys := readKeys(p, m)
		for _, c := range list {
			set[c.Where] = keys[c.Where]
		}
		out, _ = setKeys(p, cur, set)
	default:
		return errors.New("That is not one of the choices.")
	}
	if isJSON(p) && parseJSON(out) == nil {
		return errors.New("That would break the file, so nothing was saved.")
	}
	if !bytes.Equal(out, cur) {
		keep := a.own("removed", fmt.Sprintf("%d-%s", time.Now().Unix(), path.Base(p)))
		if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(keep, cur, 0o644); err != nil {
			return err
		}
		if r.HBM && sameConfig(p, out, r.theirs) { // nothing of the player's is left in it
			if err := os.Remove(a.disk(p)); err != nil {
				return err
			}
			return os.Remove(a.basePath(p))
		}
		if err := a.confWrite(p, out); err != nil {
			return err
		}
	}
	if r.HBM {
		return a.keepBase(p, r.theirs)
	}
	for _, d := range []string{"mine", "base", "theirs"} {
		os.Remove(a.own("review", d, filepath.FromSlash(p)))
	}
	return nil
}

// noteReview keeps the three versions of a pack file for the player to decide about, once the update is done.
func (a *App) noteReview(p string, base, mine, theirs []byte) {
	for d, b := range map[string][]byte{"base": base, "mine": mine, "theirs": theirs} {
		t := a.own("review.new", d, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(t), 0o755)
		os.WriteFile(t, b, 0o644)
	}
}
