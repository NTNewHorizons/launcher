package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Item names. The helper mod writes them from inside the game; until it has run once, a list made for HBM is used.

//go:embed assets/hbm-names.txt.gz
var hbmNamesGz []byte

var untold = regexp.MustCompile(`^(item|tile)\.\S+\.name$`) // the game had no word for it

type nameBook struct {
	at  time.Time
	key map[string]string // kind \t id [\t meta] -> name
}

var bookMu sync.Mutex
var book *nameBook

func readBook(rs ...io.Reader) *nameBook {
	b := &nameBook{key: map[string]string{}}
	for _, r := range rs {
		s := bufio.NewScanner(r)
		s.Buffer(nil, 1<<20)
		for s.Scan() {
			p := strings.Split(s.Text(), "\t")
			t := struct{ Kind, ID, Meta, Name string }{Kind: p[0]}
			switch {
			case untold.MatchString(p[len(p)-1]):
				continue
			case (p[0] == "i" || p[0] == "h") && len(p) == 4:
				t.Kind, t.ID, t.Meta, t.Name = "i", p[1], p[2], p[3]
			case p[0] == "o" && len(p) == 4:
				t.ID, t.Name = p[1], p[3]
			case (p[0] == "f" || p[0] == "m" || p[0] == "r") && len(p) == 3:
				t.ID, t.Name = p[1], p[2]
			default:
				continue
			}
			k := t.Kind + "\t" + t.ID + "\t" + t.Meta
			if _, ok := b.key[k]; ok {
				continue
			}
			b.key[k] = t.Name
		}
	}
	return b
}

func (a *App) names() *nameBook {
	bookMu.Lock()
	defer bookMu.Unlock()
	st, err := os.Stat(a.disk("ntnh-names.txt"))
	at := time.Time{}
	if err == nil {
		at = st.ModTime()
	}
	if book != nil && book.at.Equal(at) {
		return book
	}
	var rs []io.Reader
	if b, err := os.ReadFile(a.disk("ntnh-names.txt")); err == nil {
		rs = append(rs, bytes.NewReader(b))
	}
	if g, err := gzip.NewReader(bytes.NewReader(hbmNamesGz)); err == nil {
		rs = append(rs, g)
	}
	book = readBook(rs...)
	book.at = at
	return book
}

var oreForms = [][2]string{{"plateTriple", "Cast % Plate"}, {"plateSextuple", "Welded % Plate"}, {"wireFine", "% Wire"}, {"wireDense", "Dense % Wire"}, {"ntmpipe", "% Pipe"},
	{"dustTiny", "Tiny Pile of % Powder"}, {"dust", "% Powder"}, {"ingot", "% Ingot"}, {"nugget", "% Nugget"}, {"plate", "% Plate"}, {"billet", "% Billet"}, {"block", "Block of %"}, {"gem", "%"},
	{"ore", "% Ore"}, {"bolt", "% Bolt"}, {"shell", "% Shell"}, {"crystal", "% Crystals"}, {"stick", "% Rod"}, {"gear", "% Gear"}}

func titled(s string) string {
	w := strings.Fields(human(s))
	for i := range w {
		w[i] = upFirst(w[i])
	}
	return strings.Join(w, " ")
}

var plainWords = map[string]string{"minecraft:coal 1": "Charcoal", "minecraft:dye 0": "Ink Sac", "minecraft:dye 4": "Lapis Lazuli", "minecraft:dye 15": "Bone Meal", "minecraft:dye 3": "Cocoa Beans", "minecraft:fish 0": "Raw Fish", "minecraft:fish 1": "Raw Salmon",
	"minecraft:fish 2": "Clownfish", "minecraft:fish 3": "Pufferfish", "minecraft:sand 1": "Red Sand", "minecraft:sponge 1": "Wet Sponge", "minecraft:stonebrick 0": "Stone Bricks", "minecraft:golden_apple 1": "Enchanted Golden Apple"}

func (b *nameBook) of(kind, id, meta string) string {
	if n := b.key[kind+"\t"+id+"\t"+meta]; n != "" {
		return n
	}
	switch kind {
	case "o":
		for _, f := range oreForms {
			if x := strings.TrimPrefix(id, f[0]); x != id && x != "" && x[0] >= 'A' && x[0] <= 'Z' {
				return strings.Replace(f[1], "%", titled(x), 1)
			}
		}
		return titled(id)
	case "i":
		if n := plainWords[id+" "+meta]; n != "" {
			return n
		}
		if n := b.key["i\t"+id+"\t0"]; n != "" {
			return n + " (kind " + meta + ")"
		}
		_, x, _ := strings.Cut(id, ":")
		x = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(x, "item."), "tile."), "Item")
		if n := titled(x); n != "" && n != "Item" {
			if meta != "0" {
				n += " (kind " + meta + ")"
			}
			return n
		}
		mod, _, _ := strings.Cut(id, ":")
		return human(mod) + " item " + meta
	}
	return titled(strings.ToLower(id))
}

// Numbers travel to the page as text with a mark in front, so 1.0 stays 1.0.
const numMark = `"\u0001`

func markNums(b []byte) []byte {
	var o bytes.Buffer
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c == '"' {
			j := i + 1
			for ; j < len(b) && b[j] != '"'; j++ {
				if b[j] == '\\' {
					j++
				}
			}
			j = min(j, len(b)-1)
			o.Write(b[i : j+1])
			i = j
		} else if c == '-' || c >= '0' && c <= '9' {
			j := i
			for j < len(b) && strings.IndexByte("+-.eE0123456789", b[j]) >= 0 {
				j++
			}
			o.WriteString(numMark)
			o.Write(b[i:j])
			o.WriteByte('"')
			i = j - 1
		} else {
			o.WriteByte(c)
		}
	}
	return o.Bytes()
}

var markedNum = regexp.MustCompile(`"\\u0001(-?[0-9][0-9.eE+-]*)"`)

func plainNums(b []byte) []byte { return markedNum.ReplaceAll(b, []byte("$1")) }

type recipeSpan struct{ from, to int }

// recipeSpans finds where each entry of the top "recipes" list stands, and the list's own brackets.
func recipeSpans(b []byte) (l []recipeSpan, open, shut int, err error) {
	bad := errors.New("This recipe file has a mistake in it. Use Edit as text, or go back to HBM's recipes.")
	d := json.NewDecoder(bytes.NewReader(b))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return nil, 0, 0, bad
	}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return nil, 0, 0, bad
		}
		if k != "recipes" {
			var x json.RawMessage
			if d.Decode(&x) != nil {
				return nil, 0, 0, bad
			}
			continue
		}
		if t, e := d.Token(); e != nil || t != json.Delim('[') {
			return nil, 0, 0, bad
		}
		open = int(d.InputOffset())
		for d.More() {
			var x json.RawMessage
			if d.Decode(&x) != nil {
				return nil, 0, 0, bad
			}
			to := int(d.InputOffset())
			l = append(l, recipeSpan{to - len(x), to})
		}
		if _, e := d.Token(); e != nil {
			return nil, 0, 0, bad
		}
		return l, open, int(d.InputOffset()) - 1, nil
	}
	return nil, 0, 0, bad
}

// recipeLines writes one recipe per line, each the way one of the files it came from spells it. Merging sorts what is
// inside a recipe, and then it would no longer look like HBM's.
func recipeLines(b []byte, from ...[]byte) []byte {
	l, open, shut, err := recipeSpans(b)
	if err != nil || len(l) == 0 {
		return b
	}
	spelled := map[string]string{}
	for _, f := range from {
		fl, _, _, _ := recipeSpans(f)
		for _, s := range fl {
			if k := rawJSON(parseJSON(f[s.from:s.to]), ""); spelled[k] == "" {
				spelled[k] = compact(f[s.from:s.to])
			}
		}
	}
	var parts []string
	for _, s := range l {
		x := spelled[rawJSON(parseJSON(b[s.from:s.to]), "")]
		if x == "" {
			x = compact(b[s.from:s.to])
		}
		parts = append(parts, x)
	}
	return slices.Concat(b[:open], []byte("\n    "+strings.Join(parts, ",\n    ")+"\n  "), b[shut:])
}

func compact(b []byte) string {
	var o bytes.Buffer
	if json.Compact(&o, b) != nil {
		return string(b)
	}
	return o.String()
}

func sameValueJSON(x, y []byte) bool { return rawJSON(parseJSON(x), "") == rawJSON(parseJSON(y), "") }

func recipeCount(b []byte) int {
	l, _, _, err := recipeSpans(b)
	if err != nil {
		return 0
	}
	n := 0
	for _, s := range l {
		if compact(b[s.from:s.to]) != "{}" {
			n++
		}
	}
	return n
}

func isRecipes(p string) bool {
	return path.Dir(p) == "config/hbmRecipes" && strings.HasSuffix(p, ".json") && confPath(p)
}

// recipePaths gives the file the game reads and HBM's example beside it.
func recipePaths(p string) (real, example string) {
	base := strings.TrimPrefix(path.Base(p), "_")
	return path.Dir(p) + "/" + base, path.Dir(p) + "/_" + base
}

var usedItem = regexp.MustCompile(`"([A-Za-z0-9_|.\-]+:[^"\s]+)"(?:\s*,\s*(\d+)\s*(?:,\s*(\d+)([.\d]*))?)?`)
var usedWord = regexp.MustCompile(`"([A-Za-z][A-Za-z0-9_.]*)"`)

type goneRecipe struct {
	At     int             `json:"at"`
	Recipe json.RawMessage `json:"recipe"`
}

// pairUp tells edited recipes from deleted ones: every own entry that HBM does not have is matched to the missing HBM entry most like it.
func pairUp(own, ex []string) (was map[int]string, gone map[int]int) {
	was, gone = map[int]string{}, map[int]int{}
	where := map[string][]int{}
	for i, c := range own {
		where[c] = append(where[c], i)
	}
	at := make([]int, len(ex)) // where each HBM entry now stands, -1 if nowhere
	taken := make([]bool, len(own))
	var lost []int
	for i, c := range ex {
		if l := where[c]; len(l) > 0 {
			at[i], taken[l[0]], where[c] = l[0], true, l[1:]
		} else {
			at[i] = -1
			lost = append(lost, i)
		}
	}
	fields := func(c string) (m map[string]json.RawMessage) { json.Unmarshal([]byte(c), &m); return }
	if len(lost) <= 400 {
		for o, c := range own {
			if taken[o] {
				continue
			}
			f, best, score := fields(c), -1, 0
			for _, e := range lost {
				if at[e] >= 0 {
					continue
				}
				n := 0
				for k, v := range fields(ex[e]) {
					if string(f[k]) == string(v) {
						n++
						if k == "name" || k == "input" {
							n += 3
						}
						if k == "output" || k == "outputItem" || k == "inputItem" {
							n++
						}
					}
				}
				if n > score {
					best, score = e, n
				}
			}
			if best >= 0 {
				at[best], was[o] = o, ex[best]
			}
		}
	}
	next := 0
	for i := range ex {
		if at[i] >= 0 {
			next = at[i] + 1
		} else {
			gone[i] = next
		}
	}
	return
}

type recipeBook struct {
	Path    string                     `json:"path"`
	Title   string                     `json:"title"`
	Note    string                     `json:"note,omitempty"`
	Own     bool                       `json:"own"`     // the player's list is in use
	Back    bool                       `json:"back"`    // HBM's own list can be put back
	Exact   bool                       `json:"exact"`   // names come from the game itself
	Recipes json.RawMessage            `json:"recipes"` // with marked numbers
	Changed []int                      `json:"changed"`
	Was     map[string]json.RawMessage `json:"was"`  // changed entry -> HBM's version of it
	Gone    []goneRecipe               `json:"gone"` // HBM's recipes the player deleted
	Names   map[string]string          `json:"names"`
}

func (a *App) recipes(p string) (*recipeBook, error) {
	if !isRecipes(p) {
		return nil, errors.New("That is not a recipe list.")
	}
	real, ex := recipePaths(p)
	r := &recipeBook{Path: ex, Exact: exists(a.disk("ntnh-names.txt")), Names: map[string]string{}, Changed: []int{}}
	if exists(a.disk(real)) {
		r.Path, r.Own, r.Back = real, exists(a.disk(ex)), exists(a.disk(ex)) && !exists(a.pristinePath(real))
	}
	b, err := os.ReadFile(a.disk(r.Path))
	if err != nil {
		return nil, errors.New("That recipe list is not there any more.")
	}
	f := &confFile{Path: r.Path, Name: strings.TrimPrefix(r.Path, "config/")}
	a.titleHBM(f)
	r.Title = f.Title
	l, _, _, err := recipeSpans(b)
	if err != nil {
		return nil, err
	}
	var top struct {
		Comment any `json:"comment"`
	}
	json.Unmarshal(b, &top)
	r.Note, _ = top.Comment.(string)
	var own, theirs []string
	for _, s := range l {
		own = append(own, compact(b[s.from:s.to]))
	}
	words := b
	if r.Own {
		if e, err := os.ReadFile(a.disk(ex)); err == nil {
			el, _, _, _ := recipeSpans(e)
			for _, s := range el {
				theirs = append(theirs, compact(e[s.from:s.to]))
			}
			words = slices.Concat(b, e)
		}
	}
	r.Was, r.Gone = map[string]json.RawMessage{}, []goneRecipe{}
	if len(theirs) > 0 {
		has := map[string]bool{}
		for _, c := range theirs {
			has[c] = true
		}
		was, gone := pairUp(own, theirs)
		for i, c := range own {
			if !has[c] {
				r.Changed = append(r.Changed, i)
			}
			if w, ok := was[i]; ok {
				r.Was[strconv.Itoa(i)] = markNums([]byte(w))
			}
		}
		for i, c := range theirs {
			if at, ok := gone[i]; ok {
				r.Gone = append(r.Gone, goneRecipe{at, markNums([]byte(c))})
			}
		}
	}
	var o bytes.Buffer
	o.WriteByte('[')
	for i, c := range own {
		if i > 0 {
			o.WriteByte(',')
		}
		o.Write(markNums([]byte(c)))
	}
	o.WriteByte(']')
	r.Recipes = o.Bytes()
	a.names().inText(words, r.Names)
	return r, nil
}

// inText names every item, fluid and material that a recipe file mentions.
func (n *nameBook) inText(words []byte, out map[string]string) {
	for _, m := range usedItem.FindAllSubmatch(words, -1) {
		meta := string(m[3])
		if meta == "" || len(m[4]) > 0 { // 1.0 is a chance
			meta = "0"
		}
		out["i\t"+string(m[1])+"\t"+meta] = n.of("i", string(m[1]), meta)
	}
	for _, m := range usedWord.FindAllSubmatch(words, -1) {
		w := string(m[1])
		for _, k := range []string{"o", "f", "m", "r"} {
			if x := n.key[k+"\t"+w+"\t"]; x != "" {
				out[k+"\t"+w] = x
			} else if k == "o" {
				out["o\t"+w] = n.of("o", w, "")
			}
		}
	}
}

// recipeSet replaces entry i, removes it (now empty) or puts a new one there (was empty). The first change makes the player's own list.
func (a *App) recipeSet(p string, i int, was, now json.RawMessage) error {
	if !isRecipes(p) {
		return errors.New("That is not a recipe list.")
	}
	real, ex := recipePaths(p)
	src := real
	if !exists(a.disk(real)) {
		src = ex
	}
	b, err := os.ReadFile(a.disk(src))
	if err != nil {
		return errors.New("That recipe list is not there any more.")
	}
	l, open, shut, err := recipeSpans(b)
	if err != nil {
		return err
	}
	unset := func(x json.RawMessage) bool { return len(x) == 0 || string(x) == "null" }
	was, now = plainNums(was), plainNums(now)
	if !unset(now) {
		var m map[string]json.RawMessage
		if json.Unmarshal(now, &m) != nil || len(m) == 0 || len(now) > 64<<10 {
			return errors.New("That recipe is not complete.")
		}
	}
	var parts []string
	for _, s := range l {
		parts = append(parts, string(b[s.from:s.to]))
	}
	if unset(was) {
		if i < 0 || i > len(parts) || unset(now) {
			return errors.New("That recipe is not there any more.")
		}
		parts = slices.Insert(parts, i, compact(now))
	} else {
		if i < 0 || i >= len(parts) || !sameValueJSON([]byte(parts[i]), was) {
			return errors.New("The file changed in the meantime. Open the list again.")
		}
		if unset(now) {
			parts = slices.Delete(parts, i, i+1)
		} else {
			parts[i] = compact(now)
		}
	}
	mid := "\n    " + strings.Join(parts, ",\n    ") + "\n  "
	out := slices.Concat(b[:open], []byte(mid), b[shut:])
	if !json.Valid(out) {
		return errors.New("That change would break the file, so nothing was saved.")
	}
	// Back to exactly HBM's list: then the player's file is not needed, and later updates come through again.
	if e, err := os.ReadFile(a.disk(ex)); err == nil && !exists(a.pristinePath(real)) {
		if el, _, _, err := recipeSpans(e); err == nil && len(el) == len(parts) {
			same := true
			for i, s := range el {
				if !sameValueJSON(e[s.from:s.to], []byte(parts[i])) {
					same = false
					break
				}
			}
			if same {
				if exists(a.disk(real)) {
					return os.Remove(a.disk(real))
				}
				return nil
			}
		}
	}
	return a.confWrite(real, out)
}
