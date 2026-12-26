package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"
)

// Where the launcher has no window of its own for the mod sites, they open in the browser. The launcher then keeps an
// eye on the Downloads folder for a while, and adds a mod as soon as it is there.

type dropped struct {
	mu    sync.Mutex
	until time.Time
	run   bool
	id    int64
	text  string
}

type dropNote struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
}

func (d *dropped) last() *dropNote {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.id == 0 {
		return nil
	}
	return &dropNote{d.id, d.text}
}

func (d *dropped) say(s string) {
	logf("downloads: %s", s)
	d.mu.Lock()
	d.id, d.text = time.Now().UnixMilli(), s
	d.mu.Unlock()
}

type jarAt struct {
	size int64
	time time.Time
}

// jarsIn lists the mod files in a folder.
func jarsIn(dir string) map[string]jarAt {
	m := map[string]jarAt{}
	l, _ := os.ReadDir(dir)
	for _, e := range l {
		if i, err := e.Info(); err == nil && i.Mode().IsRegular() && isMod("mods/"+e.Name()) && safeRel("mods/"+e.Name()) {
			m[e.Name()] = jarAt{i.Size(), i.ModTime()}
		}
	}
	return m
}

// watchDownloads looks for half an hour, counted from the last time a site was opened. Only files that arrive after
// that are touched, and they stay in Downloads: a copy goes into the game.
func (a *App) watchDownloads(site string) {
	dir := downloads()
	d := &a.drop
	d.mu.Lock()
	d.until = time.Now().Add(30 * time.Minute)
	was := d.run
	d.run = true
	d.mu.Unlock()
	d.say(site + " is open in your browser. Download a mod for 1.7.10 there and it is added here by itself.")
	if was {
		return
	}
	seen := jarsIn(dir)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logf("panic in downloads: %v\n%s", r, debug.Stack())
			}
			d.mu.Lock()
			d.run = false
			d.mu.Unlock()
		}()
		half := map[string]jarAt{} // still growing, perhaps
		for {
			time.Sleep(time.Second)
			d.mu.Lock()
			over := time.Now().After(d.until)
			d.mu.Unlock()
			if over {
				return
			}
			for n, at := range jarsIn(dir) {
				if seen[n] == at {
					continue
				}
				if half[n] != at || at.size == 0 || exists(filepath.Join(dir, n+".part")) || exists(filepath.Join(dir, n+".crdownload")) {
					half[n] = at // look again: it has to stay the same for a second
					continue
				}
				seen[n] = at
				delete(half, n)
				d.say(a.siteTake(filepath.Join(dir, n)))
			}
		}
	}()
}
