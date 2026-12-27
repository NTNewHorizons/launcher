package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Three-way merging for pack updates: the pack's old file, the player's file, the pack's new file.

// vehFile holds the player's own Immersive Vehicles recipes. The pack ships it empty, so everything in it is an addition.
const vehFile = "config/mtscraftingoverrides.json"

// change is one thing that a new version of a file does to something the player also changed.
type change3 struct {
	ID    int     `json:"id"`
	Where string  `json:"where"` // the setting it is in
	Kind  string  `json:"kind"`  // new, gone, changed: only the update did that. both: the player changed it as well
	Was   *string `json:"was"`
	Mine  *string `json:"mine"`
	New   *string `json:"new"`
	Take  bool    `json:"take"` // whether merging takes the update's version
}

// picker decides about one change. Without one, merging does what change3.Take says.
type picker func(c change3) bool

// counted hands out numbers in the order of the changes and notes them down. take holds the player's own choices.
func counted(take map[int]bool, out *[]change3) picker {
	n := 0
	return func(c change3) bool {
		c.ID = n
		n++
		if out != nil {
			*out = append(*out, c)
		}
		if t, ok := take[c.ID]; ok {
			return t
		}
		return c.Take
	}
}

func (p picker) ask(c change3) bool {
	c.Take = c.Kind != "both"
	if p == nil {
		return c.Take
	}
	return p(c)
}

// alike tells whether two entries are one and the same thing, edited. Recipes go by their name, or by something they share.
func alike(x, y string) bool {
	if !strings.HasPrefix(x, "{") || !strings.HasPrefix(y, "{") {
		return true
	}
	var a, b map[string]json.RawMessage
	if json.Unmarshal([]byte(x), &a) != nil || json.Unmarshal([]byte(y), &b) != nil {
		return true
	}
	if a["name"] != nil || b["name"] != nil {
		return string(a["name"]) == string(b["name"])
	}
	known, same := false, false
	for k, v := range a {
		if strings.HasPrefix(k, "input") || strings.HasPrefix(k, "output") {
			known = true
			same = same || b[k] != nil && string(b[k]) == string(v)
		}
	}
	return same || !known
}

// sameThing tells whether two ingredients like "mts:screws:48" differ in nothing but the amount.
func sameThing(x, y string) bool {
	i, j := strings.LastIndexByte(x, ':'), strings.LastIndexByte(y, ':')
	return i > 0 && j > 0 && x[0] == '"' && x[:i] == y[:j]
}

// listEdits says what became of every entry of base: kept, replaced or taken out, and what was put in behind which entry.
func listEdits(base, now []string) (to []*string, more [][]string, ok bool) {
	to, more = make([]*string, len(base)), make([][]string, len(base)+1)
	lo, hb, hn := 0, len(base), len(now)
	for lo < hb && lo < hn && base[lo] == now[lo] {
		to[lo] = &base[lo]
		lo++
	}
	for hb > lo && hn > lo && base[hb-1] == now[hn-1] {
		hb, hn = hb-1, hn-1
		to[hb] = &base[hb]
	}
	b, n := base[lo:hb], now[lo:hn]
	if len(b)*len(n) > 25_000_000 {
		return nil, nil, false
	}
	w := len(n) + 1
	lcs := make([]int32, (len(b)+1)*w)
	for i := len(b) - 1; i >= 0; i-- {
		for j := len(n) - 1; j >= 0; j-- {
			if b[i] == n[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else {
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	for i, j := 0, 0; i < len(b) || j < len(n); {
		if i < len(b) && j < len(n) && b[i] == n[j] {
			to[lo+i] = &b[i]
			i, j = i+1, j+1
			continue
		}
		// A run of differences: entries that belong together are replacements, the rest is new or gone.
		i0, j0 := i, j
		for (i < len(b) || j < len(n)) && !(i < len(b) && j < len(n) && b[i] == n[j]) {
			if j >= len(n) || i < len(b) && lcs[(i+1)*w+j] >= lcs[i*w+j+1] {
				i++
			} else {
				j++
			}
		}
		used := make([]bool, j-j0)
		for x := i0; x < i; x++ {
			for y := range used {
				if !used[y] && sameThing(b[x], n[j0+y]) {
					to[lo+x], used[y] = &n[j0+y], true
					break
				}
			}
		}
		for x := i0; x < i; x++ {
			for y := range used {
				if to[lo+x] == nil && !used[y] && alike(b[x], n[j0+y]) {
					to[lo+x], used[y] = &n[j0+y], true
					break
				}
			}
		}
		for y, u := range used {
			if !u {
				more[lo+i] = append(more[lo+i], n[j0+y])
			}
		}
	}
	return to, more, true
}

// mergeList carries the player's edits of a list into the pack's new list. Where both changed the same entry, the player's stays.
func mergeList(where string, base, mine, theirs []string, pick picker) ([]string, bool) {
	m, mAdd, ok1 := listEdits(base, mine)
	t, tAdd, ok2 := listEdits(base, theirs)
	if !ok1 || !ok2 {
		return nil, false
	}
	hasT, hasM := map[string]bool{}, map[string]bool{}
	for _, x := range theirs {
		hasT[x] = true
	}
	for _, x := range mine {
		hasM[x] = true
	}
	var out []string
	add := func(i int) {
		for _, x := range tAdd[i] {
			if hasM[x] || pick.ask(change3{Where: where, Kind: "new", New: &x}) {
				out = append(out, x)
			}
		}
		for _, x := range mAdd[i] {
			if !hasT[x] {
				out = append(out, x)
			}
		}
	}
	same := func(x, y *string) bool { return x == y || x != nil && y != nil && *x == *y }
	for i := range base {
		add(i)
		x := m[i]
		if !same(t[i], &base[i]) && !same(t[i], x) {
			kind := "both"
			if same(x, &base[i]) {
				if kind = "changed"; t[i] == nil {
					kind = "gone"
				}
			}
			if pick.ask(change3{Where: where, Kind: kind, Was: &base[i], Mine: x, New: t[i]}) {
				x = t[i]
			}
		}
		if x != nil {
			out = append(out, *x)
		}
	}
	add(len(base))
	return out, true
}

// mergeValue settles one setting that the player changed.
func mergeValue(p, key, base, mine, theirs string, pick picker) string {
	if sameValue(base, theirs) || sameValue(mine, theirs) {
		return mine
	}
	if isList(base) && isList(mine) && isList(theirs) {
		b, m, t := listItems(base), listItems(mine), listItems(theirs)
		if plain := func(l []string) bool {
			return !slices.ContainsFunc(l, func(x string) bool {
				_, e := strconv.ParseFloat(x, 64)
				return e == nil || x == "true" || x == "false"
			})
		}; plain(b) && plain(m) && plain(t) { // in a list of numbers the place counts, so that one stays whole
			if l, ok := mergeList(key, b, m, t, pick); ok {
				return listValue(l)
			}
		}
	} else if isJSON(p) {
		b, ok1 := jsonEntries(base)
		m, ok2 := jsonEntries(mine)
		t, ok3 := jsonEntries(theirs)
		if ok1 && ok2 && ok3 {
			if l, ok := mergeList(key, b, m, t, pick); ok {
				return "[" + strings.Join(l, ",") + "]"
			}
		}
	}
	if pick.ask(change3{Where: key, Kind: "both", Was: &base, Mine: &mine, New: &theirs}) {
		return theirs
	}
	return mine
}

// jsonEntries splits a list of texts, lists or objects. Lists of plain numbers do not count: their places have a meaning.
func jsonEntries(raw string) ([]string, bool) {
	l, ok := parseJSON([]byte(raw)).([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, len(l))
	for i, x := range l {
		switch x.(type) {
		case string, []any, map[string]any:
			out[i] = rawJSON(x, "")
		default:
			return nil, false
		}
	}
	return out, true
}

// addedKeys lists what the player's JSON file has and the pack's never had.
func addedKeys(p string, base, mine []byte) map[string]string {
	out := map[string]string{}
	if !isJSON(p) {
		return out
	}
	b := parseJSON(base)
	for k, v := range readKeys(p, mine) {
		if !gameOwn.MatchString(k) && !jsonHas(b, k) {
			out[k] = v
		}
	}
	return out
}

// jsonHas tells whether the path is there, or ends early at something that is not an object.
func jsonHas(v any, key string) bool {
	for _, k := range strings.Split(key, "\x1f")[1:] {
		m, ok := v.(map[string]any)
		if !ok {
			return true
		}
		if v, ok = m[k]; !ok {
			return false
		}
	}
	return true
}

// addJSON puts entries into a JSON file that are not in it yet, and leaves the rest of the text alone.
func addJSON(data []byte, set map[string]string) ([]byte, int) {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	n := 0
	for _, k := range keys {
		if !json.Valid([]byte(set[k])) || jsonHas(parseJSON(data), k) {
			continue
		}
		parts := strings.Split(k, "\x1f")[1:]
		at, used, empty := jsonRoom(data, parts)
		if at < 0 {
			continue
		}
		v := rawJSON(parseJSON([]byte(set[k])), "")
		for i := len(parts) - 1; i > used; i-- {
			v = "{" + rawJSON(parts[i], "") + ": " + v + "}"
		}
		v = "\n" + strings.Repeat("  ", used+1) + rawJSON(parts[used], "") + ": " + v
		if !empty {
			v = "," + v
		} else {
			v += "\n" + strings.Repeat("  ", used)
		}
		out := slices.Concat(data[:at], []byte(v), data[at:])
		if json.Valid(bytes.TrimPrefix(out, []byte("\xef\xbb\xbf"))) {
			data = out
			n++
		}
	}
	return data, n
}

// jsonRoom finds the deepest object on the path that exists: where a new entry goes, how many steps of the path led there, and if it is empty.
func jsonRoom(b []byte, parts []string) (at, used int, empty bool) {
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return -1, 0, false
	}
	at, empty = int(d.InputOffset()), true
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return -1, 0, false
		}
		if used < len(parts)-1 && fmt.Sprint(k) == parts[used] {
			t, err := d.Token()
			if err != nil || t != json.Delim('{') {
				return -1, 0, false
			}
			used++
			at, empty = int(d.InputOffset()), true
			continue
		}
		var x json.RawMessage
		if d.Decode(&x) != nil {
			return -1, 0, false
		}
		at, empty = int(d.InputOffset()), false
	}
	return
}
