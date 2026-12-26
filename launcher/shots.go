package main

import (
	"errors"
	"image"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Shot struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
	Size int64     `json:"size"`
}

func isShot(n string) bool {
	switch strings.ToLower(filepath.Ext(n)) {
	case ".png", ".jpg", ".jpeg":
		return n == filepath.Base(n) && safeRel("screenshots/"+n)
	}
	return false
}

func (a *App) shots() []Shot {
	res := []Shot{}
	l, _ := os.ReadDir(a.disk("screenshots"))
	for _, e := range l {
		i, err := e.Info()
		if err == nil && i.Mode().IsRegular() && isShot(e.Name()) && i.Size() > 0 && time.Since(i.ModTime()) > time.Second { // else the game may still be writing it
			res = append(res, Shot{e.Name(), i.ModTime(), i.Size()})
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].At.After(res[j].At) })
	return res
}

var drawing = make(chan bool, 2) // pictures made smaller at the same time

const thumbW = 360

// thumb gives a small version of a screenshot, made once.
func (a *App) thumb(name string) (string, error) {
	from := a.disk("screenshots/" + name)
	st, err := os.Stat(from)
	if err != nil {
		return "", err
	}
	to := a.own("thumbs", name+"."+strconv.FormatInt(st.ModTime().Unix(), 36)+".jpg")
	if exists(to) {
		return to, nil
	}
	drawing <- true
	defer func() { <-drawing }()
	f, err := os.Open(from)
	if err != nil {
		return "", err
	}
	defer f.Close()
	c, _, err := image.DecodeConfig(f)
	if err != nil || c.Width < 1 || c.Height < 1 || c.Width*c.Height > 80<<20 {
		return "", errors.New("not a picture")
	}
	f.Seek(0, 0)
	im, _, err := image.Decode(f)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return "", err
	}
	o, err := os.CreateTemp(filepath.Dir(to), "new-*")
	if err != nil {
		return "", err
	}
	err = jpeg.Encode(o, shrink(im, thumbW), &jpeg.Options{Quality: 82})
	if e := o.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = replaceFile(o.Name(), to)
	}
	if err != nil {
		os.Remove(o.Name())
		return "", err
	}
	return to, nil
}

// shrink averages blocks of pixels.
func shrink(im image.Image, w int) image.Image {
	b := im.Bounds()
	if b.Dx() <= w {
		return im
	}
	h := max(1, b.Dy()*w/b.Dx())
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+(y+1)*b.Dy()/h
		for x := 0; x < w; x++ {
			x0, x1 := b.Min.X+x*b.Dx()/w, b.Min.X+(x+1)*b.Dx()/w
			var r, g, bl, n uint32
			for v := y0; v < max(y1, y0+1); v++ {
				for u := x0; u < max(x1, x0+1); u++ {
					p, q, s, _ := im.At(u, v).RGBA()
					r, g, bl, n = r+p>>8, g+q>>8, bl+s>>8, n+1
				}
			}
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = uint8(r/n), uint8(g/n), uint8(bl/n), 255
		}
	}
	return out
}

// serveShot answers for shot/<name> and thumb/<name>.
func (a *App) serveShot(w http.ResponseWriter, r *http.Request, p string) bool {
	kind, n, _ := strings.Cut(p, "/")
	if kind != "shot" && kind != "thumb" {
		return false
	}
	if !isShot(n) || !a.installed() {
		http.NotFound(w, r)
		return true
	}
	f := a.disk("screenshots/" + n)
	if kind == "thumb" {
		t, err := a.thumb(n)
		if err != nil {
			http.NotFound(w, r)
			return true
		}
		f = t
	}
	w.Header().Set("Content-Type", picture(f))
	w.Header().Set("Cache-Control", "max-age=3600")
	http.ServeFile(w, r, f)
	return true
}

func (a *App) shotRoutes(m map[string]apiFunc) {
	m["shots"] = func(r *http.Request, in func(any) error) (any, error) { return a.shots(), nil }
	m["shot/open"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct{ Name string }
		if err := in(&q); err != nil {
			return nil, err
		}
		if !isShot(q.Name) || !exists(a.disk("screenshots/"+q.Name)) {
			return nil, errors.New("That screenshot is gone.")
		}
		openPath(a.disk("screenshots/" + q.Name))
		return nil, nil
	}
}
