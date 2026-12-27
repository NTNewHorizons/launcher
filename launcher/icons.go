package main

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
)

// The helper mod draws every item once and puts the pictures into ntnh-icons.zip in the game folder. They come from the
// player's own mods, so the launcher itself carries none.
const iconsZip = "ntnh-icons.zip"

type iconBook struct {
	at   int64
	file map[string]*zip.File
	of   map[string]string // kind \t id [\t meta] -> name in the zip
}

var iconMu sync.Mutex
var iconsNow *iconBook

// iconStamp changes when there are new pictures. 0 means there are none.
func (a *App) iconStamp() int64 {
	st, err := os.Stat(a.disk(iconsZip))
	if err != nil {
		return 0
	}
	return st.ModTime().UnixMilli()
}

func (a *App) icons() *iconBook {
	at := a.iconStamp()
	iconMu.Lock()
	defer iconMu.Unlock()
	if iconsNow != nil && iconsNow.at == at {
		return iconsNow
	}
	b := &iconBook{at: at, file: map[string]*zip.File{}, of: map[string]string{}}
	iconsNow = b
	// Read whole: an open file could not be replaced by the game on Windows.
	raw, err := os.ReadFile(a.disk(iconsZip))
	if err != nil {
		return b
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return b
	}
	for _, f := range z.File {
		b.file[f.Name] = f
	}
	for _, l := range strings.Split(string(b.read("index.txt")), "\n") {
		if i := strings.LastIndexByte(l, '\t'); i > 0 {
			b.of[l[:i]] = l[i+1:] + ".png"
		}
	}
	return b
}

func (b *iconBook) read(name string) []byte {
	f := b.file[name]
	if f == nil || f.UncompressedSize64 > 64<<20 {
		return nil
	}
	r, err := f.Open()
	if err != nil {
		return nil
	}
	defer r.Close()
	d, _ := io.ReadAll(io.LimitReader(r, 64<<20))
	return d
}

// picture finds the one for an ingredient as recipes write it. kind is f for fluids and m for molten materials.
func (b *iconBook) picture(n *nameBook, kind, s string) []byte {
	if kind == "f" || kind == "m" {
		return b.read(b.of[kind+"\t"+s])
	}
	k, id, meta := n.lookup(s)
	if k == "o" {
		return b.read(b.of["o\t"+id])
	}
	for _, m := range []string{meta, "0"} {
		if d := b.read(b.of["i\t"+id+"\t"+m]); d != nil {
			return d
		}
	}
	mod, item, _ := strings.Cut(id, ":") // part of a vehicle pack
	return b.read(b.of["i\timmersivevehicleslegacy:"+mod+"."+item+"\t0"])
}

// serveIcon answers for icon?kind=&id=.
func (a *App) serveIcon(w http.ResponseWriter, r *http.Request, p string) bool {
	if p != "icon" {
		return false
	}
	q := r.URL.Query()
	var d []byte
	if a.root != "" {
		d = a.icons().picture(a.names(), q.Get("kind"), q.Get("id"))
	}
	if d == nil {
		http.NotFound(w, r)
		return true
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "max-age=86400") // the address has the stamp in it
	w.Write(d)
	return true
}
