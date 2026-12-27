package main

import (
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
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// The Config page: every mod's settings as switches and boxes, compared with the pack's own values.

type confItem struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Raw     string   `json:"raw"`
	Section string   `json:"section,omitempty"`
	About   string   `json:"about,omitempty"` // explains the whole section
	Type    string   `json:"type"`            // bool int num text list nums
	Value   string   `json:"value"`
	Pack    *string  `json:"pack,omitempty"` // only when it differs from the pack
	Note    string   `json:"note,omitempty"`
	Min     string   `json:"min,omitempty"`
	Max     string   `json:"max,omitempty"`
	Options []string `json:"options,omitempty"`
}

type confFile struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Count   int    `json:"count"`
	Changed int    `json:"changed"`
	Title   string `json:"title"`
	Hint    string `json:"hint,omitempty"`
	Example bool   `json:"example,omitempty"` // the game ignores it until it is switched on
	Twin    bool   `json:"twin,omitempty"`    // switched on from an example
	Pack    bool   `json:"pack"`
	Recipes int    `json:"recipes,omitempty"`
	Things  int    `json:"things,omitempty"` // vehicles and parts with a recipe page of their own
	items   []confItem
}

type confGroup struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Files   []*confFile `json:"files"`
	Count   int         `json:"count"`
	Changed int         `json:"changed"`
	Other   bool        `json:"other,omitempty"` // no installed mod goes by this name
}

var confMu sync.Mutex
var confCache = map[string]struct {
	sum   string
	items []confItem
}{}

var numPrefix = regexp.MustCompile(`^(\d+\.[A-Za-z0-9]*_|[A-Z]\[?:|\d+_|[A-Z]+_\d+_)`)

// human turns enablePlutoniumOre or MAX_CLOCK into words.
func human(s string) string {
	s = strings.Trim(s, `"`)
	if strings.Contains(s, " ") {
		return s
	}
	s = joined.Replace(numPrefix.ReplaceAllString(s, ""))
	var w []string
	var cur []rune
	r := []rune(s)
	cut := func() {
		if len(cur) > 0 {
			w = append(w, string(cur))
			cur = nil
		}
	}
	for i, c := range r {
		if c == '_' || c == '-' || c == '.' {
			cut()
			continue
		}
		if unicode.IsUpper(c) && i > 0 && (unicode.IsLower(r[i-1]) || unicode.IsDigit(r[i-1]) || unicode.IsUpper(r[i-1]) && i+1 < len(r) && unicode.IsLower(r[i+1])) {
			cut()
		}
		cur = append(cur, c)
	}
	cut()
	shout := s == strings.ToUpper(s)
	for i, x := range w {
		if shout || x != strings.ToUpper(x) || len(x) == 1 {
			w[i] = strings.ToLower(x)
		}
		if y := shortForms[strings.ToLower(x)]; y != "" {
			w[i] = y
		}
	}
	out := strings.Join(w, " ")
	if out == "" {
		return s
	}
	c, n := utf8.DecodeRuneInString(out)
	return string(unicode.ToUpper(c)) + out[n:]
}

var rangeRe = regexp.MustCompile(`(?i)\s*\[range:\s*(\S+)\s*~\s*([^\s,\]]+)\s*(?:,\s*default:.*)?\]\s*$`)
var defaultRe = regexp.MustCompile(`(?i)\s*\[default:.*\]\s*$`)
var optList = regexp.MustCompile(`(?is)(?:possible|valid|allowed) values?\s*(?:are)?\s*:?\s*\[([^\[\]]+)\]`)
var optPipe = regexp.MustCompile(`(?i)(?:possible|valid|allowed) values?\s*(?:are)?\s*:?\s*((?:\w+\|)+\w+)`)

func (it *confItem) comment(c string) {
	if m := rangeRe.FindStringSubmatch(c); m != nil {
		if it.Type == "int" || it.Type == "num" {
			// Ranges as wide as the number type say nothing.
			if f, err := strconv.ParseFloat(m[1], 64); err == nil && f > -2147483648 {
				it.Min = m[1]
			}
			if f, err := strconv.ParseFloat(m[2], 64); err == nil && f < 2147483647 {
				it.Max = m[2]
			}
		}
		c = rangeRe.ReplaceAllString(c, "")
	}
	c = defaultRe.ReplaceAllString(c, "")
	if it.Type == "text" {
		var o []string
		if m := optList.FindStringSubmatch(c); m != nil {
			o = strings.Split(m[1], ",")
		} else if m := optPipe.FindStringSubmatch(c); m != nil {
			o = strings.Split(m[1], "|")
		}
		for i := range o {
			o[i] = strings.TrimSpace(o[i])
		}
		if len(o) > 1 && slices.Contains(o, it.Value) {
			it.Options = o
		}
	}
	it.Note = strings.TrimSpace(c)
}

// confItems reads a file's settings in the order they stand in it. Nil means text only.
func confItems(p string, data []byte) []confItem {
	var out []confItem
	about := map[string]string{}
	if isJSON(p) {
		l, err := jsonSpans(data)
		if err != nil || len(l) > 3000 {
			return nil
		}
		comments := map[string]string{} // some mods write {"value": ..., "comment": "..."}
		for _, s := range l {
			if g, ok := strings.CutSuffix(s.key, "\x1fcomment"); ok && data[s.from] == '"' {
				var v string
				json.Unmarshal(data[s.from:s.to], &v)
				comments[g] = strings.TrimSpace(v)
			}
		}
		for _, s := range l {
			parts := strings.Split(strings.TrimPrefix(s.key, "\x1f"), "\x1f")
			raw := string(data[s.from:s.to])
			it := confItem{Key: s.key, Raw: strings.Join(parts, "."), Name: human(parts[len(parts)-1]), Value: raw}
			for _, x := range parts[:len(parts)-1] {
				if it.Section != "" {
					it.Section += ", "
				}
				it.Section += human(x)
			}
			nameHBM(p, parts, &it)
			group := ""
			if len(parts) > 1 {
				group = parts[len(parts)-2]
			}
			it.explain(p, group, parts[len(parts)-1])
			if i := strings.LastIndex(s.key, "\x1f"); i > 0 {
				if c, ok := comments[s.key[:i]]; ok {
					if s.key[i+1:] == "comment" {
						continue
					}
					if s.key[i+1:] == "value" {
						it.Name, it.Note, it.Section = human(group), c, ""
						for _, x := range parts[:len(parts)-2] {
							if it.Section != "" {
								it.Section += ", "
							}
							it.Section += human(x)
						}
					}
				}
			}
			if k := strings.ToLower(parts[len(parts)-1]); k == "info" && raw[0] == '"' {
				var v string
				json.Unmarshal([]byte(raw), &v)
				about[it.Section] = upFirst(v)
			}
			switch {
			case raw == "true" || raw == "false":
				it.Type = "bool"
			case raw[0] == '"':
				it.Type = "text"
				json.Unmarshal([]byte(raw), &it.Value)
				if k := strings.ToLower(parts[len(parts)-1]); k == "info" || k == "description" || strings.HasPrefix(k, "_") || strings.ContainsAny(it.Value, "\r\n") {
					continue
				}
			case raw[0] == '-' || raw[0] >= '0' && raw[0] <= '9':
				it.Type = "num"
			case numList.MatchString(raw):
				it.Type, it.Value = "nums", numsShown(raw)
			default:
				continue // lists of things are easier as text
			}
			// HBM writes some keys twice; the game uses the last one, and a change goes to both.
			if i := slices.IndexFunc(out, func(x confItem) bool { return x.Key == it.Key }); i >= 0 {
				out[i] = it
				continue
			}
			out = append(out, it)
		}
		for i := range out {
			if x := about[out[i].Section]; x != "" {
				out[i].About = x
			}
		}
		return out
	}
	if !keyed(p) {
		return nil
	}
	// Comments stand above the setting they explain.
	notes := map[string]string{}
	if strings.HasSuffix(strings.ToLower(p), ".cfg") {
		var cat, c, box []string
		in := false
		for _, l := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
			tr := strings.TrimSpace(l)
			if in {
				in = tr != ">"
				continue
			}
			if strings.HasPrefix(tr, "#") {
				if x := strings.TrimSpace(strings.TrimLeft(tr, "#")); x != "" && strings.Trim(x, "-#") != "" {
					c = append(c, x)
				} else if x == "" && len(tr) > 1 {
					box, c = c, nil // the end of a framed text above a section
				} else if x != "" && strings.Contains(x, "-") {
					c = nil // the line under a framed title
				}
				continue
			}
			k := ""
			if m := cfgLine.FindStringSubmatch(l); m != nil {
				k = m[2]
			} else if m := cfgList.FindStringSubmatch(l); m != nil {
				k, in = m[2], true
			} else if strings.HasSuffix(tr, "<") {
				in = true
			} else if m := cfgOpen.FindStringSubmatch(l); m != nil {
				cat = append(cat, strings.Trim(m[1], `"`))
				if len(c) == 0 {
					c = box
				}
				box = nil
				about[strings.Join(cat, "/")] = strings.Join(c, " ")
			} else if tr == "}" && len(cat) > 0 {
				cat = cat[:len(cat)-1]
			}
			if k != "" {
				notes[strings.Join(cat, "/")+"/"+k] = strings.Join(c, " ")
			}
			c = nil
		}
	}
	cfg := strings.HasSuffix(strings.ToLower(p), ".cfg")
	eachKey(p, data, func(k, v string) (string, bool) {
		it := confItem{Key: k, Value: v, Type: "text"}
		name := k
		if cfg {
			i := strings.LastIndex(k, "/")
			for {
				// the name itself may hold a slash: it starts at the last "/X:" pair
				if i >= 0 && i+2 < len(k) && strings.IndexByte("BIDS", k[i+1]) >= 0 && k[i+2] == ':' {
					break
				}
				if i <= 0 {
					break
				}
				i = strings.LastIndex(k[:i], "/")
			}
			if i < 0 {
				return "", false
			}
			name = k[i+3:]
			it.About = about[k[:i]]
			for _, x := range strings.Split(k[:i], "/") {
				if y := hbmTopics[x]; y != "" && p == "config/hbm.cfg" {
					x = y
				}
				if x = upFirst(human(x)); x != "" {
					if it.Section != "" {
						it.Section += ", "
					}
					it.Section += x
				}
			}
			it.Type = map[byte]string{'B': "bool", 'I': "int", 'D': "num", 'S': "text"}[k[i+1]]
		} else if v == "true" || v == "false" {
			it.Type = "bool"
		}
		if isList(v) {
			it.Type, it.Value = "list", strings.Join(listItems(v), "\n")
		}
		it.Raw, it.Name = strings.Trim(name, `"`), human(name)
		it.comment(notes[k])
		it.explain(p, "", it.Raw)
		out = append(out, it)
		return "", false
	})
	return out
}

func (a *App) confRead(p string) (*confFile, []byte, error) {
	st, err := os.Stat(a.disk(p))
	if err != nil || st.Size() > 1<<20 && (p != vehFile || st.Size() > 16<<20) {
		return nil, nil, errors.New("That file is not there any more.")
	}
	b, err := os.ReadFile(a.disk(p))
	if err != nil {
		return nil, nil, err
	}
	f := &confFile{Path: p, Name: strings.TrimPrefix(p, "config/")}
	base, noBase := a.pristine(p)
	f.Pack = noBase == nil
	a.titleHBM(f)
	if p == vehFile {
		if f.Things = len(a.vehiclePacks()); f.Things > 0 {
			f.Title = "Recipes"
			if l, err := a.vehicles(); err == nil {
				for _, it := range l.Items {
					if it.Changed {
						f.Changed++
					}
				}
			} else {
				f.Changed = 1
			}
			return f, b, nil
		}
	}
	if isRecipes(p) {
		confMu.Lock()
		defer confMu.Unlock()
		sum := fmt.Sprint(st.ModTime().UnixNano(), st.Size())
		c, ok := confCache["#"+p]
		if !ok || c.sum != sum {
			c.sum, c.items = sum, make([]confItem, recipeCount(b))
			confCache["#"+p] = c
		}
		f.Recipes = len(c.items)
		if !f.Example && !f.Twin && noBase == nil && !sameConfig(p, base, b) {
			f.Changed = 1
		}
		return f, b, nil
	}
	if f.Example {
		return f, b, nil
	}
	confMu.Lock()
	defer confMu.Unlock()
	sum := fmt.Sprint(st.ModTime().UnixNano(), st.Size(), a.now().version)
	if c, ok := confCache[p]; ok && c.sum == sum {
		f.items = c.items
	} else {
		f.items = confItems(p, b)
		if noBase == nil {
			was := map[string]string{}
			for _, it := range confItems(p, base) {
				was[it.Key] = it.Value
			}
			for i := range f.items {
				it := &f.items[i]
				if w, ok := was[it.Key]; ok && !sameValue(w, it.Value) {
					it.Pack = &w
				}
			}
		}
		confCache[p] = struct {
			sum   string
			items []confItem
		}{sum, f.items}
	}
	f.Count = len(f.items)
	if !ownFiles.MatchString(p) {
		for _, it := range f.items {
			if it.Pack != nil && !gameOwn.MatchString(it.Key) && (it.Type != "list" || editedList(p, it.Key)) {
				f.Changed++
			}
		}
		if f.items == nil && noBase == nil && !sameConfig(p, base, b) {
			f.Changed = 1
		}
	}
	return f, b, nil
}

func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func (a *App) confGroups() []*confGroup {
	type named struct{ key, id, name string }
	var known []named
	for _, m := range a.listMods() {
		id := squash(m.Name)
		for _, x := range append([]string{m.Name, prettyStem(m.Path)}, m.IDs...) {
			name := strings.TrimSpace(plainText(m.Name))
			if slices.Contains(m.IDs, "hbm") {
				name = "HBM's Nuclear Tech Mod"
			}
			if k := squash(x); k != "" {
				known = append(known, named{k, id, name})
			}
		}
	}
	groupOf := func(p string) (string, string, bool) {
		top, _, _ := strings.Cut(strings.TrimPrefix(p, "config/"), "/")
		raw := strings.TrimSuffix(top, path.Ext(top))
		k := squash(raw)
		if vehNames[k] { // Immersive Vehicles still goes by its first name, MTS, here
			for _, n := range known {
				if strings.HasPrefix(n.key, "immersivevehicles") {
					return n.id, n.name, false
				}
			}
		}
		best := named{}
		for _, n := range known {
			if n.key == k {
				return n.id, n.name, false
			}
			if len(n.key) >= 5 && strings.HasPrefix(k, n.key) || n.key == "hbm" && strings.HasPrefix(k, "hbm") || len(k) >= 6 && strings.HasPrefix(n.key, k) {
				if len(n.key) > len(best.key) {
					best = n
				}
			}
		}
		if best.key != "" {
			return best.id, best.name, false
		}
		return k, human(raw), true
	}
	var files []string
	root := a.disk("config")
	filepath.WalkDir(root, func(f string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		r, _ := filepath.Rel(a.game(), f)
		r = filepath.ToSlash(r)
		if d.IsDir() {
			if confSkip.MatchString(r + "/x") {
				return fs.SkipDir
			}
			return nil
		}
		if confPath(r) && !modderFiles[r] {
			files = append(files, r)
		}
		return nil
	})
	read := make([]*confFile, len(files))
	for i, p := range files {
		if f, _, err := a.confRead(p); err == nil {
			read[i] = f
		}
	}
	by := map[string]*confGroup{}
	var out []*confGroup
	for i, p := range files {
		if read[i] == nil {
			continue
		}
		id, name, other := groupOf(p)
		g := by[id]
		if g == nil {
			g = &confGroup{ID: id, Name: name, Other: other}
			by[id] = g
			out = append(out, g)
		}
		g.Files = append(g.Files, read[i])
		g.Count += read[i].Count
		g.Changed += read[i].Changed
	}
	for _, g := range out {
		sort.SliceStable(g.Files, func(i, j int) bool { return g.Files[i].Count > g.Files[j].Count })
	}
	hbm := func(g *confGroup) bool { return strings.HasPrefix(g.Files[0].Path, "config/hbm") }
	sort.SliceStable(out, func(i, j int) bool {
		if x, y := hbm(out[i]), hbm(out[j]); x != y {
			return x
		}
		if out[i].Other != out[j].Other {
			return out[j].Other
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

type confHit struct {
	Path string `json:"path"`
	Mod  string `json:"mod"`
	File string `json:"file"`
	confItem
}

// confSearch looks through every setting of every mod, or of one. An empty search lists what the player changed.
func (a *App) confSearch(q, mod string) (hits []confHit, more bool) {
	words := strings.Fields(strings.ToLower(q))
	type scored struct {
		confHit
		s int
	}
	var l []scored
	for _, g := range a.confGroups() {
		if mod != "" && g.ID != mod {
			continue
		}
		for _, f := range g.Files {
			for _, it := range f.items {
				if len(words) == 0 {
					if it.Pack != nil && !ownFiles.MatchString(f.Path) && !gameOwn.MatchString(it.Key) && (it.Type != "list" || editedList(f.Path, it.Key)) {
						l = append(l, scored{confHit{f.Path, g.Name, f.Title, it}, 0})
					}
					continue
				}
				name := strings.ToLower(it.Name + " " + it.Raw + " " + it.Section)
				rest := strings.ToLower(it.Note + " " + f.Title + " " + strings.ReplaceAll(it.Key, "\x1f", " "))
				if mod == "" {
					rest += " " + strings.ToLower(g.Name+" "+f.Path)
				}
				s := 0
				for _, w := range words {
					if strings.Contains(name, w) {
						s += 2
					} else if strings.Contains(rest, w) {
						s++
					} else {
						s = -1
						break
					}
				}
				if s > 0 {
					if s *= 2; it.Note != "" {
						s++ // explained settings before generated ones
					}
					l = append(l, scored{confHit{f.Path, g.Name, f.Title, it}, s})
				}
			}
		}
	}
	sort.SliceStable(l, func(i, j int) bool { return l[i].s > l[j].s })
	if more = len(l) > 150; more {
		l = l[:150]
	}
	hits = []confHit{}
	for _, x := range l {
		hits = append(hits, x.confHit)
	}
	return
}

// confSet changes one setting; a nil value puts the pack's value back.
func (a *App) confSet(p, key string, val *string) (*confItem, error) {
	f, b, err := a.confRead(p)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(f.items, func(x confItem) bool { return x.Key == key })
	if i < 0 {
		return nil, errors.New("That setting is not in the file any more.")
	}
	it := f.items[i]
	if val == nil {
		if it.Pack == nil {
			return &it, nil
		}
		val = it.Pack
	}
	v := *val
	switch it.Type {
	case "bool":
		if v != "true" && v != "false" {
			return nil, errors.New("That can only be true or false.")
		}
	case "int", "num":
		v = strings.TrimSpace(v)
		var n float64
		if it.Type == "int" {
			var k int64
			if k, err = strconv.ParseInt(v, 10, 32); err != nil {
				return nil, errors.New("Type a whole number.")
			}
			n = float64(k)
		} else if n, err = strconv.ParseFloat(v, 64); err != nil || !json.Valid([]byte(v)) {
			return nil, errors.New("Type a number, such as 0.5.")
		}
		lo, e1 := strconv.ParseFloat(it.Min, 64)
		hi, e2 := strconv.ParseFloat(it.Max, 64)
		if e1 == nil && n < lo || e2 == nil && n > hi {
			switch {
			case it.Min == "":
				return nil, fmt.Errorf("The highest this can go is %s.", it.Max)
			case it.Max == "":
				return nil, fmt.Errorf("The lowest this can go is %s.", it.Min)
			}
			return nil, fmt.Errorf("Pick a number from %s to %s.", it.Min, it.Max)
		}
	case "nums":
		raw := "[" + strings.Join(strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }), ",") + "]"
		if n := strings.Count(it.Value, ",") + 1; !numList.MatchString(raw) || !json.Valid([]byte(raw)) || strings.Count(raw, ",")+1 != n {
			return nil, fmt.Errorf("Type %d numbers with a comma between them.", n)
		}
		v = raw
	case "list":
		var l []string
		for _, x := range strings.Split(strings.ReplaceAll(v, "\r", ""), "\n") {
			if x = strings.TrimSpace(x); x != "" && x != ">" && !strings.Contains(x, listMark) {
				l = append(l, x)
			}
		}
		v = listValue(l)
	default:
		if strings.ContainsAny(v, "\r\n"+listMark) {
			return nil, errors.New("This has to stay on one line.")
		}
	}
	if isJSON(p) && it.Type == "text" {
		v = rawJSON(v, "")
	}
	set := map[string]string{key: v}
	out, n := setKeys(p, b, set)
	if n > 0 {
		if err := a.confWrite(p, out); err != nil {
			return nil, err
		}
		a.markLists(p, set)
		a.mu.Lock()
		a.save()
		a.mu.Unlock()
	}
	if f, _, err = a.confRead(p); err != nil {
		return nil, err
	}
	for _, x := range f.items {
		if x.Key == key {
			return &x, nil
		}
	}
	return nil, errors.New("The setting could not be read back.")
}

// confText saves a whole file typed by hand.
func (a *App) confText(p, text string) error {
	old, err := os.ReadFile(a.disk(p))
	if err != nil {
		return errors.New("That file is not there any more.")
	}
	// The game never reads HBM's examples, so a changed one becomes the player's own list.
	if d, b := path.Split(p); strings.HasPrefix(p, "config/hbm") && strings.HasPrefix(b, "_") && !exists(a.pristinePath(p)) {
		p = d + strings.TrimPrefix(b, "_")
	}
	if isJSON(p) && json.Valid(old) {
		var v any
		if err := json.Unmarshal([]byte(text), &v); err != nil {
			var se *json.SyntaxError
			if errors.As(err, &se) {
				at := min(int(se.Offset), len(text))
				return fmt.Errorf("Line %d has a mistake, so nothing was saved: %s.", 1+strings.Count(text[:at], "\n"), se.Error())
			}
			return err
		}
	}
	if strings.HasSuffix(strings.ToLower(p), ".cfg") && strings.Count(string(old), "{")-strings.Count(string(old), "}") == 0 && strings.Count(text, "{") != strings.Count(text, "}") {
		return errors.New("A { or } is missing, so nothing was saved.")
	}
	if err := a.confWrite(p, []byte(text)); err != nil {
		return err
	}
	was, set := readKeys(p, old), map[string]string{}
	for k, v := range readKeys(p, []byte(text)) {
		if isList(v) && was[k] != v {
			set[k] = v
		}
	}
	a.markLists(p, set)
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.save()
}

func (a *App) confReset(p string) error {
	b, err := a.pristine(p)
	if err != nil {
		return errors.New("The pack has no version of this file to go back to.")
	}
	return a.confWrite(p, b)
}
