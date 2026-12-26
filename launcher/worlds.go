package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---- NBT, only what level.dat and servers.dat need ----

type nbtReader struct {
	r *bytes.Reader
}

func (n nbtReader) str() string {
	var l uint16
	n.num(&l)
	b := make([]byte, l)
	if _, err := io.ReadFull(n.r, b); err != nil {
		panic(err)
	}
	return string(b)
}

func (n nbtReader) num(v any) {
	if err := binary.Read(n.r, binary.BigEndian, v); err != nil {
		panic(err)
	}
}

func (n nbtReader) value(t byte, depth int) any {
	if depth > 64 {
		panic("nbt too deep")
	}
	size := func(w int) int {
		var l int32
		n.num(&l)
		if l < 0 || int(l) > n.r.Len()/max(1, w) {
			panic("nbt length")
		}
		return int(l)
	}
	switch t {
	case 1:
		var v int8
		n.num(&v)
		return int64(v)
	case 2:
		var v int16
		n.num(&v)
		return int64(v)
	case 3:
		var v int32
		n.num(&v)
		return int64(v)
	case 4:
		var v int64
		n.num(&v)
		return v
	case 5:
		var v float32
		n.num(&v)
		return float64(v)
	case 6:
		var v float64
		n.num(&v)
		return v
	case 7:
		b := make([]byte, size(1))
		io.ReadFull(n.r, b)
		return b
	case 8:
		return n.str()
	case 9:
		var et byte
		n.num(&et)
		c := size(0)
		l := make([]any, 0, min(c, 1024))
		for i := 0; i < c && et != 0; i++ {
			l = append(l, n.value(et, depth+1))
		}
		return l
	case 10:
		m := map[string]any{}
		for {
			var et byte
			n.num(&et)
			if et == 0 {
				return m
			}
			k := n.str()
			m[k] = n.value(et, depth+1)
		}
	case 11:
		b := make([]int32, size(4))
		binary.Read(n.r, binary.BigEndian, b)
		return b
	}
	panic("nbt type")
}

func readNBT(b []byte) (m map[string]any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("damaged data file")
		}
	}()
	if len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b {
		g, e := gzip.NewReader(bytes.NewReader(b))
		if e != nil {
			return nil, e
		}
		if b, e = io.ReadAll(io.LimitReader(g, 64<<20)); e != nil {
			return nil, e
		}
	}
	n := nbtReader{bytes.NewReader(b)}
	var t byte
	n.num(&t)
	n.str()
	m, _ = n.value(t, 0).(map[string]any)
	return m, nil
}

type World struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Last     time.Time `json:"last"`
	Mode     string    `json:"mode"`
	Hardcore bool      `json:"hardcore"`
	Cheats   bool      `json:"cheats"`
	Days     int64     `json:"days"`
	Hours    float64   `json:"hours"`
	Size     int64     `json:"size"`
}

var colorCode = regexp.MustCompile(`§.|\x{FFFD}[0-9a-fk-orA-FK-OR]|&#[0-9a-fA-F]{6}|&[0-9a-fk-orzA-FK-ORZ]`)

func plainText(s string) string {
	return strings.TrimSpace(colorCode.ReplaceAllString(strings.ToValidUTF8(s, "\uFFFD"), ""))
}

func (a *App) worlds() []World { return worldsIn(a.disk("saves")) }

func worldsIn(saves string) []World {
	res := []World{}
	l, _ := os.ReadDir(saves)
	for _, e := range l {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(saves, e.Name())
		b, err := os.ReadFile(filepath.Join(dir, "level.dat"))
		if err != nil {
			continue
		}
		w := World{ID: e.Name(), Name: e.Name(), Mode: "Survival"}
		if m, err := readNBT(b); err == nil {
			d, _ := m["Data"].(map[string]any)
			i := func(k string) int64 { v, _ := d[k].(int64); return v }
			if s, _ := d["LevelName"].(string); plainText(s) != "" {
				w.Name = plainText(s)
			}
			w.Last = time.UnixMilli(i("LastPlayed"))
			w.Mode = map[int64]string{1: "Creative", 2: "Adventure"}[i("GameType")]
			if w.Mode == "" {
				w.Mode = "Survival"
			}
			w.Hardcore, w.Cheats = i("hardcore") != 0, i("allowCommands") != 0
			w.Days, w.Hours = i("DayTime")/24000, float64(i("Time"))/72000
		}
		w.Size = worldSize(dir)
		res = append(res, w)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Last.After(res[j].Last) })
	return res
}

var sizes sync.Map

func worldSize(dir string) int64 {
	st, err := os.Stat(filepath.Join(dir, "level.dat"))
	if err != nil {
		return 0
	}
	k := dir + st.ModTime().String()
	if v, ok := sizes.Load(k); ok {
		return v.(int64)
	}
	n := dirSize(dir)
	sizes.Store(k, n)
	return n
}

// ---- servers ----

type ServerView struct {
	Server
	Kind   string  `json:"kind"` // mine, game, official
	Status *Status `json:"status,omitempty"`
}

type Status struct {
	Online  bool      `json:"online"`
	Players int       `json:"players"`
	Max     int       `json:"max"`
	Ping    int64     `json:"ping"`
	Text    string    `json:"text"`
	Version string    `json:"version"`
	At      time.Time `json:"-"`
}

type pingCache struct {
	mu   sync.Mutex
	m    map[string]*Status
	busy map[string]bool
	off  map[string]string
	offT time.Time
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.\-]{0,250})$`)

// cleanAddr accepts host or host:port as Minecraft 1.7.10 does.
func cleanAddr(s string) (string, error) {
	s = strings.TrimSpace(s)
	h, p, has := strings.Cut(s, ":")
	if !hostRe.MatchString(h) {
		return "", errors.New("Type the server address, like play.example.com or 123.45.67.89:25565.")
	}
	if has {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("The number after the colon must be a port between 1 and 65535.")
		}
	}
	return s, nil
}

func (a *App) gameServers() []Server {
	b, err := os.ReadFile(a.disk("servers.dat"))
	if err != nil {
		return nil
	}
	m, err := readNBT(b)
	if err != nil {
		return nil
	}
	var res []Server
	l, _ := m["servers"].([]any)
	for _, x := range l {
		s, _ := x.(map[string]any)
		ip, _ := s["ip"].(string)
		n, _ := s["name"].(string)
		if ip, err := cleanAddr(ip); err == nil {
			res = append(res, Server{plainText(n), ip})
		}
	}
	return res
}

func (a *App) official() map[string]string {
	c := &a.ping
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.offT) > 30*time.Minute {
		c.offT = time.Now()
		if c.off == nil {
			c.off = map[string]string{"[Official] Balefire": "bf.ntnewhorizons.com", "[Official] Digamma": "drx.ntnewhorizons.com:25568"}
		}
		go func() {
			var m map[string]string
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if getJSON(ctx, "https://raw.githubusercontent.com/NTNewHorizons/NTNewHorizons.github.io/main/servers.json", &m) == nil && len(m) > 0 {
				c.mu.Lock()
				c.off = m
				c.mu.Unlock()
			}
		}()
	}
	return c.off
}

func (a *App) servers() []*ServerView {
	a.mu.Lock()
	mine := append([]Server{}, a.st.Servers...)
	a.mu.Unlock()
	res := []*ServerView{}
	seen := map[string]bool{}
	add := func(s Server, kind string) {
		k := strings.TrimSuffix(strings.ToLower(s.Addr), ":25565")
		if seen[k] {
			return
		}
		seen[k] = true
		if s.Name == "" {
			s.Name = s.Addr
		}
		res = append(res, &ServerView{Server: s, Kind: kind})
	}
	for _, s := range mine {
		add(s, "mine")
	}
	for _, s := range a.gameServers() {
		add(s, "game")
	}
	var off []Server
	for n, ad := range a.official() {
		if ad, err := cleanAddr(ad); err == nil {
			off = append(off, Server{plainText(n), ad})
		}
	}
	sort.Slice(off, func(i, j int) bool { return off[i].Name < off[j].Name })
	for _, s := range off {
		add(s, "official")
	}
	c := &a.ping
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m, c.busy = map[string]*Status{}, map[string]bool{}
	}
	for _, s := range res {
		st := c.m[s.Addr]
		s.Status = st
		if (st == nil || time.Since(st.At) > 30*time.Second) && !c.busy[s.Addr] {
			c.busy[s.Addr] = true
			go func(ad string) {
				r := pingServer(ad)
				r.At = time.Now()
				c.mu.Lock()
				c.m[ad] = r
				delete(c.busy, ad)
				c.mu.Unlock()
			}(s.Addr)
		}
	}
	return res
}

func pingServer(addr string) (st *Status) {
	st = &Status{}
	defer func() { recover() }()
	host, port := addr, "25565"
	if h, p, ok := strings.Cut(addr, ":"); ok {
		host, port = h, p
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		_, l, err := net.DefaultResolver.LookupSRV(ctx, "minecraft", "tcp", host)
		cancel()
		if err == nil && len(l) > 0 {
			host, port = strings.TrimSuffix(l[0].Target, "."), strconv.Itoa(int(l[0].Port))
		}
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 5*time.Second)
	if err != nil {
		return
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(6 * time.Second))
	varint := func(b *bytes.Buffer, v int) {
		for u := uint32(v); ; u >>= 7 {
			if u < 128 {
				b.WriteByte(byte(u))
				return
			}
			b.WriteByte(byte(u) | 128)
		}
	}
	send := func(body []byte) {
		var o bytes.Buffer
		varint(&o, len(body))
		o.Write(body)
		c.Write(o.Bytes())
	}
	var h bytes.Buffer
	h.WriteByte(0)
	varint(&h, 5)
	varint(&h, len(host))
	h.WriteString(host)
	n, _ := strconv.Atoi(port)
	binary.Write(&h, binary.BigEndian, uint16(n))
	h.WriteByte(1)
	send(h.Bytes())
	t := time.Now()
	send([]byte{0})
	readV := func() int {
		v := 0
		var b [1]byte
		for i := 0; i < 5; i++ {
			if _, err := io.ReadFull(c, b[:]); err != nil {
				panic(err)
			}
			v |= int(b[0]&127) << (7 * i)
			if b[0] < 128 {
				return v
			}
		}
		panic("varint")
	}
	readV()
	readV()
	l := readV()
	if l < 2 || l > 4<<20 {
		return
	}
	b := make([]byte, l)
	if _, err := io.ReadFull(c, b); err != nil {
		return
	}
	var r struct {
		Version struct{ Name string }
		Players struct{ Max, Online int }
		Desc    json.RawMessage `json:"description"`
	}
	if json.Unmarshal(b, &r) != nil {
		return
	}
	st.Online, st.Players, st.Max, st.Ping, st.Version = true, r.Players.Online, r.Players.Max, time.Since(t).Milliseconds(), r.Version.Name
	var flat func(v any) string
	flat = func(v any) string {
		switch x := v.(type) {
		case string:
			return x
		case map[string]any:
			s, _ := x["text"].(string)
			if e, ok := x["extra"].([]any); ok {
				for _, y := range e {
					s += flat(y)
				}
			}
			return s
		}
		return ""
	}
	var d any
	json.Unmarshal(r.Desc, &d)
	st.Text = strings.Join(strings.Fields(plainText(flat(d))), " ")
	return
}
