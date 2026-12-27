package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Forge .cfg files and simple key=value files are compared setting by setting, so a tweak
// survives a pack update that rewrote the rest of the file.

var cfgLine = regexp.MustCompile(`^(\s*)([BIDS]:(?:"[^"]*"|[^=<]+?))=(.*?)\s*$`)
var cfgOpen = regexp.MustCompile(`^\s*("[^"]*"|[^\s#{}<>=][^#{}<>=]*?)\s*\{\s*$`)
var propLine = regexp.MustCompile(`^()([A-Za-z0-9_.\-]+)\s*[=:](.*?)\s*$`)

// Values the mods keep for themselves; not a choice anyone made.
var gameOwn = regexp.MustCompile(`(?i)digest|daycheck|lastloaded|lastchecked|configversion|threadedRendering`)

func keyed(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".cfg", ".properties", ".ini", ".json":
		return true
	}
	return path.Base(p) == "options.txt" || path.Base(p) == "optionsnf.txt"
}

// A list setting ("S:name < ... >") travels as one value: this mark in front of every entry.
const listMark = "\x1e"

var cfgList = regexp.MustCompile(`^(\s*)([BIDS]:(?:"[^"]*"|[^=<]+?))\s*<\s*$`)

func isList(v string) bool { return strings.HasPrefix(v, listMark) }

func listValue(items []string) string {
	var b strings.Builder
	for _, x := range items {
		b.WriteString(listMark + strings.TrimSpace(x))
	}
	if b.Len() == 0 {
		return listMark
	}
	return b.String()
}

func listItems(v string) []string {
	if v = strings.TrimPrefix(v, listMark); v == "" {
		return []string{}
	}
	return strings.Split(v, listMark)
}

// eachKey walks the settings of a file; f may return a new value.
func eachKey(p string, data []byte, f func(key, val string) (string, bool)) []byte {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	cfg := strings.HasSuffix(strings.ToLower(p), ".cfg")
	out := make([]string, 0, len(lines))
	var cat []string
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		tr := strings.TrimSpace(l)
		if tr == "" || strings.HasPrefix(tr, "#") || strings.HasPrefix(tr, ";") || strings.HasPrefix(tr, "//") {
			out = append(out, l)
			continue
		}
		if cfg {
			if m := cfgLine.FindStringSubmatch(l); m != nil {
				k := strings.Join(cat, "/") + "/" + m[2]
				if v, ok := f(k, m[3]); ok && !isList(v) {
					l = m[1] + m[2] + "=" + v
				}
				out = append(out, l)
				continue
			}
			if strings.HasSuffix(tr, "<") {
				end := i + 1
				for end < len(lines) && strings.TrimSpace(lines[end]) != ">" {
					end++
				}
				if m := cfgList.FindStringSubmatch(l); m != nil && end < len(lines) {
					if v, ok := f(strings.Join(cat, "/")+"/"+m[2], listValue(lines[i+1:end])); ok && isList(v) {
						out = append(out, l)
						for _, x := range listItems(v) {
							if x != ">" {
								out = append(out, m[1]+"    "+x)
							}
						}
						out = append(out, lines[end])
						i = end
						continue
					}
				}
				end = min(end, len(lines)-1)
				out = append(out, lines[i:end+1]...)
				i = end
				continue
			}
			if m := cfgOpen.FindStringSubmatch(l); m != nil {
				cat = append(cat, strings.Trim(m[1], `"`))
			} else if tr == "}" && len(cat) > 0 {
				cat = cat[:len(cat)-1]
			}
			out = append(out, l)
			continue
		}
		if m := propLine.FindStringSubmatchIndex(l); m != nil {
			if v, ok := f(l[m[4]:m[5]], strings.TrimSpace(l[m[6]:m[7]])); ok {
				for m[6] < m[7] && (l[m[6]] == ' ' || l[m[6]] == '\t') {
					m[6]++
				}
				l = l[:m[6]] + v + l[m[7]:]
			}
		}
		out = append(out, l)
	}
	return []byte(strings.Join(out, "\n"))
}

// Mods keep lists of their own in config files too, so a changed list only counts as the
// player's once it was edited in the launcher or came with a setup.
var lists struct {
	sync.Mutex
	m map[string]bool
}

func editedList(p, k string) bool {
	lists.Lock()
	defer lists.Unlock()
	return lists.m[p+"\n"+k]
}

func (a *App) markLists(p string, set map[string]string) {
	lists.Lock()
	defer lists.Unlock()
	for k, v := range set {
		if id := p + "\n" + k; isList(v) && !lists.m[id] {
			if lists.m == nil {
				lists.m = map[string]bool{}
			}
			lists.m[id] = true
			a.mu.Lock()
			a.st.Lists = append(a.st.Lists, id)
			a.mu.Unlock()
		}
	}
}

func isJSON(p string) bool { return strings.HasSuffix(strings.ToLower(p), ".json") }

func parseJSON(b []byte) any {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return nil
	}
	return v
}

func rawJSON(v any, indent string) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", indent)
	e.Encode(v)
	return strings.TrimRight(b.String(), "\n")
}

// jsonLeaves flattens objects to path -> value; lists count as one value.
func jsonLeaves(v any, at string, out map[string]string) {
	if m, ok := v.(map[string]any); ok {
		for k, x := range m {
			jsonLeaves(x, at+"\x1f"+k, out)
		}
		return
	}
	out[at] = rawJSON(v, "")
}

type jspan struct {
	key      string
	from, to int
}

// jsonSpans finds where each value of a JSON file sits, in file order.
func jsonSpans(b []byte) (out []jspan, err error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var walk func(at string) error
	walk = func(at string) error {
		from := int(d.InputOffset())
		for from < len(b) && strings.IndexByte(" \t\r\n:,", b[from]) >= 0 {
			from++
		}
		if from < len(b) && b[from] == '{' {
			d.Token()
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return err
				}
				if err := walk(at + "\x1f" + fmt.Sprint(k)); err != nil {
					return err
				}
			}
			_, err := d.Token()
			return err
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return err
		}
		out = append(out, jspan{at, from, int(d.InputOffset())})
		return nil
	}
	err = walk("")
	return
}

func setJSON(data []byte, set map[string]string) ([]byte, int) {
	l, err := jsonSpans(data)
	if err != nil {
		return data, 0
	}
	n := 0
	for i := len(l) - 1; i >= 0; i-- {
		raw, ok := set[l[i].key]
		if !ok || !json.Valid([]byte(raw)) {
			continue
		}
		v := rawJSON(parseJSON([]byte(raw)), "")
		if rawJSON(parseJSON(data[l[i].from:l[i].to]), "") != v {
			data = slices.Concat(data[:l[i].from], []byte(v), data[l[i].to:])
			n++
		}
	}
	return data, n
}

func readKeys(p string, data []byte) map[string]string {
	m := map[string]string{}
	if isJSON(p) {
		jsonLeaves(parseJSON(data), "", m)
		return m
	}
	eachKey(p, data, func(k, v string) (string, bool) { m[k] = v; return "", false })
	return m
}

// changedKeys lists settings whose value differs from the pack's own file.
func changedKeys(p string, base, mine []byte) map[string]string {
	b := readKeys(p, base)
	out := map[string]string{}
	for k, v := range readKeys(p, mine) {
		if o, ok := b[k]; ok && !sameValue(o, v) && !gameOwn.MatchString(k) && (!isList(v) || editedList(p, k)) {
			out[k] = v
		}
	}
	if p == vehFile {
		maps.Copy(out, addedKeys(p, base, mine))
	}
	return out
}

func sameValue(a, b string) bool {
	if a == b {
		return true
	}
	t := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		if strings.Contains(s, ".") {
			s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		}
		return s
	}
	return t(a) == t(b)
}

func setKeys(p string, data []byte, set map[string]string) ([]byte, int) {
	if isJSON(p) {
		out, n := setJSON(data, set)
		if p == vehFile {
			more, k := addJSON(out, set)
			return more, n + k
		}
		return out, n
	}
	n := 0
	out := eachKey(p, data, func(k, v string) (string, bool) {
		if w, ok := set[k]; ok && w != v && isList(w) == isList(v) {
			n++
			return w, true
		}
		return "", false
	})
	return out, n
}

// mergeConfig puts the player's changed settings, and entries of their own, into the pack's new file.
func mergeConfig(p string, base, mine, theirs []byte) ([]byte, int) {
	return mergePick(p, base, mine, theirs, nil)
}

// mergePick does the same, with a say in everything that both changed.
func mergePick(p string, base, mine, theirs []byte, pick picker) ([]byte, int) {
	if !keyed(p) {
		return theirs, 0
	}
	set, was, now := changedKeys(p, base, mine), readKeys(p, base), readKeys(p, theirs)
	for _, k := range slices.Sorted(maps.Keys(set)) {
		if t, ok := now[k]; ok {
			v := set[k]
			if b, ok := was[k]; ok {
				set[k] = mergeValue(p, k, b, v, t, pick)
			} else if !sameValue(v, t) && pick.ask(change3{Where: k, Kind: "both", Mine: &v, New: &t}) {
				set[k] = t
			}
		}
	}
	out, n := setKeys(p, theirs, set)
	more, k := addJSON(out, addedKeys(p, base, mine))
	if n+k > 0 && isRecipes(p) {
		more = recipeLines(more, theirs, mine)
	}
	return more, n + k
}

// sameConfig ignores rewrites that games do by themselves: order, comments, spacing.
func sameConfig(p string, a, b []byte) bool {
	if bytes.Equal(a, b) {
		return true
	}
	if strings.HasSuffix(strings.ToLower(p), ".json") {
		var x, y any
		if json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil {
			return reflect.DeepEqual(x, y)
		}
	}
	norm := func(d []byte) map[string]int {
		m := map[string]int{}
		for _, l := range strings.Split(string(d), "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "//") || strings.HasPrefix(l, "~CONFIG") {
				continue
			}
			m[l]++
		}
		return m
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

// Files the player may see or change.
var confSkip = regexp.MustCompile(`(?i)^config/(betterquesting/(DefaultQuests|resources|saved).*|identity|oauth.*|.*/lang/.*|xaeropatreon\.txt|craftpresence\.json|usercache.*|(.*/)?readme\.txt|localconfig-example\.txt|Betterloadingscreen/tips/.*)$`)

func confPath(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".cfg", ".json", ".properties", ".ini", ".txt", ".yaml", ".toml", ".xml", ".recipes", ".recipe":
		return strings.HasPrefix(p, "config/") && safeRel(p) && !confSkip.MatchString(p)
	}
	return false
}

func (a *App) confWrite(p string, b []byte) error {
	t := a.disk(p) + ".ntnh-new"
	if err := os.WriteFile(t, b, 0o644); err != nil {
		return err
	}
	if err := replaceFile(t, a.disk(p)); err != nil {
		os.Remove(t)
		return err
	}
	return nil
}

// confSave is confWrite for what the player changed.
func (a *App) confSave(p string, b []byte) error {
	was, _ := os.ReadFile(a.disk(p))
	if err := a.confWrite(p, b); err != nil {
		return err
	}
	if gameRunning(a.root) {
		return a.noteOpenEdit(p, was, b)
	}
	return nil
}
