package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ModInfo is what a mod file says about itself.
type ModInfo struct {
	IDs     []string `json:"ids"`
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Desc    string   `json:"desc"`
	Authors string   `json:"authors"`
	URL     string   `json:"url"`
	Needs   []string `json:"needs"` // mod ids it cannot run without
	Core    bool     `json:"core"`
}

type cachedInfo struct {
	Size int64    `json:"size"`
	Time int64    `json:"time"`
	Info *ModInfo `json:"info"`
}

type modCache struct {
	mu     sync.Mutex
	loaded bool
	dirty  bool
	m      map[string]cachedInfo
}

func (c *modCache) reset() {}

// forget drops what is in memory; the next look reads the list of the copy in use.
func (c *modCache) forget() {
	c.mu.Lock()
	c.loaded, c.dirty = false, false
	c.mu.Unlock()
}

func (a *App) modInfo(rel string) *ModInfo {
	p := a.disk(rel)
	st, err := os.Stat(p)
	if err != nil {
		return &ModInfo{}
	}
	key := strings.TrimSuffix(rel, ".disabled")
	c := &a.mods
	c.mu.Lock()
	if !c.loaded {
		c.loaded = true
		c.m = map[string]cachedInfo{}
		readJSON(a.own("modinfo.json"), &c.m)
	}
	if h, ok := c.m[key]; ok && h.Size == st.Size() && h.Time == st.ModTime().Unix() && h.Info != nil {
		c.mu.Unlock()
		return h.Info
	}
	c.mu.Unlock()
	info, err := readModInfo(p)
	if err != nil {
		logf("mod info of %s: %v", rel, err)
		info = &ModInfo{}
	}
	c.mu.Lock()
	c.m[key] = cachedInfo{st.Size(), st.ModTime().Unix(), info}
	c.dirty = true
	c.mu.Unlock()
	return info
}

func (a *App) saveModInfo() {
	c := &a.mods
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dirty {
		c.dirty = false
		writeJSON(a.own("modinfo.json"), c.m)
	}
}

func readModInfo(p string) (*ModInfo, error) {
	z, err := zip.OpenReader(p)
	if err != nil {
		return nil, errors.New("this is not a working mod file")
	}
	defer z.Close()
	info := &ModInfo{}
	add := func(l *[]string, s string) {
		s = strings.TrimSpace(s)
		if s != "" && !contains(*l, s) {
			*l = append(*l, s)
		}
	}
	for _, f := range z.File {
		switch {
		case f.Name == "mcmod.info":
			b := readZip(f, 1<<20)
			for i, m := range parseMcmod(b) {
				add(&info.IDs, m.ID)
				if i == 0 {
					info.Name, info.Version, info.Desc, info.URL = m.Name, m.Version, strings.TrimSpace(m.Description), m.URL
					info.Authors = strings.Join(append(m.Authors, m.AuthorList...), ", ")
				}
			}
		case f.Name == "META-INF/MANIFEST.MF":
			info.Core = info.Core || bytes.Contains(readZip(f, 1<<20), []byte("FMLCorePlugin"))
		case strings.HasSuffix(f.Name, ".class") && f.UncompressedSize64 < 4<<20:
			b := readZip(f, 4<<20)
			if !bytes.Contains(b, []byte("Lcpw/mods/fml/common/Mod;")) {
				continue
			}
			m := modAnnotation(b)
			if m == nil {
				continue
			}
			add(&info.IDs, m["modid"])
			if info.Name == "" {
				info.Name = m["name"]
			}
			if v := m["version"]; v != "" && (info.Version == "" || strings.ContainsAny(info.Version, "$@{")) {
				info.Version = v
			}
			for _, d := range strings.Split(m["dependencies"], ";") {
				k, v, _ := strings.Cut(strings.TrimSpace(d), ":")
				if k == "required-after" || k == "required-before" || k == "required" {
					id, _, _ := strings.Cut(v, "@")
					if l := strings.ToLower(id); l != "forge" && l != "fml" && l != "mcp" && l != "*" {
						add(&info.Needs, id)
					}
				}
			}
		}
	}
	if strings.ContainsAny(info.Version, "$@{") {
		info.Version = ""
	}
	// A jar that holds several mods can need itself.
	keep := info.Needs[:0]
	for _, n := range info.Needs {
		self := false
		for _, id := range info.IDs {
			self = self || strings.EqualFold(id, n)
		}
		if !self {
			keep = append(keep, n)
		}
	}
	info.Needs = keep
	return info, nil
}

func readZip(f *zip.File, limit int64) []byte {
	r, err := f.Open()
	if err != nil {
		return nil
	}
	defer r.Close()
	b, _ := io.ReadAll(io.LimitReader(r, limit))
	return b
}

type mcmod struct {
	ID          string   `json:"modid"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Version     string   `json:"version"`
	URL         string   `json:"url"`
	Authors     []string `json:"authors"`
	AuthorList  []string `json:"authorList"`
}

var badComma = regexp.MustCompile(`,(\s*[\]}])`)

func parseMcmod(b []byte) []mcmod {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	for try := 0; try < 2; try++ {
		var raw []json.RawMessage
		var wrap struct {
			ModList []json.RawMessage `json:"modList"`
		}
		if json.Unmarshal(b, &raw) != nil {
			if json.Unmarshal(b, &wrap) == nil {
				raw = wrap.ModList
			}
		}
		var out []mcmod
		for _, r := range raw {
			var m mcmod
			json.Unmarshal(r, &m) // keeps what it can when one field is odd
			if m.ID != "" || m.Name != "" {
				out = append(out, m)
			}
		}
		if len(out) > 0 {
			return out
		}
		// Many old mods ship slightly broken JSON: raw newlines in text, trailing commas.
		var fix bytes.Buffer
		in := false
		for i := 0; i < len(b); i++ {
			switch c := b[i]; {
			case c == '"' && (i == 0 || b[i-1] != '\\'):
				in = !in
				fix.WriteByte(c)
			case in && (c == '\n' || c == '\r' || c == '\t'):
				fix.WriteByte(' ')
			default:
				fix.WriteByte(c)
			}
		}
		b = badComma.ReplaceAll(fix.Bytes(), []byte("$1"))
	}
	return nil
}

// modAnnotation reads the string values of the @Mod annotation of a class file.
func modAnnotation(b []byte) (res map[string]string) {
	defer func() {
		if recover() != nil {
			res = nil
		}
	}()
	u2 := func(p int) int { return int(binary.BigEndian.Uint16(b[p:])) }
	u4 := func(p int) int { return int(binary.BigEndian.Uint32(b[p:])) }
	n := u2(8)
	cp := make([]string, n)
	p := 10
	for i := 1; i < n; i++ {
		switch b[p] {
		case 1:
			l := u2(p + 1)
			cp[i] = string(b[p+3 : p+3+l])
			p += 3 + l
		case 3, 4, 9, 10, 11, 12, 17, 18:
			p += 5
		case 5, 6:
			p += 9
			i++
		case 7, 8, 16, 19, 20:
			p += 3
		case 15:
			p += 4
		default:
			return nil
		}
	}
	p += 6
	p += 2 + 2*u2(p)
	attrs := func(f func(name string, at int)) {
		c := u2(p)
		p += 2
		for ; c > 0; c-- {
			l := u4(p + 2)
			if f != nil {
				f(cp[u2(p)], p+6)
			}
			p += 6 + l
		}
	}
	for k := 0; k < 2; k++ {
		c := u2(p)
		p += 2
		for ; c > 0; c-- {
			p += 6
			attrs(nil)
		}
	}
	attrs(func(name string, q int) {
		if name != "RuntimeVisibleAnnotations" {
			return
		}
		var anno func() (string, map[string]string)
		var value func() string
		value = func() string {
			t := b[q]
			q++
			switch t {
			case 'e':
				q += 4
			case '@':
				anno()
			case '[':
				c := u2(q)
				q += 2
				for ; c > 0; c-- {
					value()
				}
			default:
				v := cp[u2(q)]
				q += 2
				return v
			}
			return ""
		}
		anno = func() (string, map[string]string) {
			t := cp[u2(q)]
			c := u2(q + 2)
			q += 4
			m := map[string]string{}
			for ; c > 0; c-- {
				k := cp[u2(q)]
				q += 2
				m[k] = value()
			}
			return t, m
		}
		c := u2(q)
		q += 2
		for ; c > 0; c-- {
			if t, m := anno(); t == "Lcpw/mods/fml/common/Mod;" {
				res = m
			}
		}
	})
	return res
}

var hashTail = regexp.MustCompile(`(?i)-(?:[0-9a-f]*\d[0-9a-f]*)(-snapshot)?$`)
var verTail = regexp.MustCompile(`(?i)(?:[-_ .+\[(]+(?:mc-?)?\[?\(?v?\.?|v)\d[\w.+\-\])\[( ]*$`)

// stem is a file name without its version: the part that stays the same between updates.
func stem(p string) string {
	n := strings.TrimSuffix(strings.TrimSuffix(path.Base(p), ".disabled"), ".jar")
	for _, x := range []string{"GTNH_", "NTNH_"} {
		n = strings.TrimPrefix(n, x)
	}
	n = regexp.MustCompile(`^(?:\[?1\.7\.10\]?[-_ ]*)`).ReplaceAllString(n, "")
	n = hashTail.ReplaceAllString(n, "")
	s := verTail.ReplaceAllString(n, "")
	if len(s) < 2 {
		s = n
	}
	return strings.ToLower(strings.Trim(s, "-_ .+"))
}

func prettyStem(p string) string {
	n := strings.TrimSuffix(strings.TrimSuffix(path.Base(p), ".disabled"), ".jar")
	for _, x := range []string{"GTNH_", "NTNH_"} {
		n = strings.TrimPrefix(n, x)
	}
	n = regexp.MustCompile(`^(?:\[?1\.7\.10\]?[-_ ]*)`).ReplaceAllString(n, "")
	n = hashTail.ReplaceAllString(n, "")
	s := strings.Trim(verTail.ReplaceAllString(n, ""), "-_ .+")
	if len(s) < 2 {
		return n
	}
	return s
}

func now() time.Time { return time.Now() }
