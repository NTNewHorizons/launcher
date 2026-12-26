package main

import (
	"context"
	_ "embed"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
)

// Mods come from the Modrinth and CurseForge websites, shown in a small window of the launcher. site.js picks the
// 1.7.10 file there, and whatever is downloaded goes straight into the pack.

//go:embed site.js
var siteJS string

// CurseForge is not narrowed to Forge: many old files carry no loader, and would be hidden.
var sites = map[string]string{
	"Modrinth":   "https://modrinth.com/discover/mods?g=categories:forge&v=1.7.10",
	"CurseForge": "https://www.curseforge.com/minecraft/search?class=mc-mods&version=1.7.10&sortBy=relevancy&page=1&pageSize=20",
}

type site struct {
	mu   sync.Mutex
	open bool
	get  sync.Mutex // one download at a time
}

var cfFileID = regexp.MustCompile(`/files/(\d+)/download`)

// siteAddr turns a download that a page started into the address of a mod file on the site's own file server, and its
// name. path is where the browser would have put it.
func siteAddr(u, path string) (string, string, error) {
	p, err := url.Parse(u)
	if err != nil {
		return "", "", err
	}
	name := p.Path[strings.LastIndex(p.Path, "/")+1:]
	if m := cfFileID.FindStringSubmatch(p.Path); m != nil && p.Scheme == "https" && p.Host == "www.curseforge.com" {
		name = path[strings.LastIndexAny(path, `/\`)+1:]
		id, _ := strconv.Atoi(m[1])
		u = cfURL(cfFile{ID: id, Name: name})
	}
	if !hostAllowed(u) || !isMod("mods/"+name) || !safeRel("mods/"+name) {
		return "", "", errors.New("Only mod files from Modrinth and CurseForge can be added here.")
	}
	return u, name, nil
}

// siteGet fetches what a page wanted to download and adds it. The launcher does this itself because the browser
// part asks about every .jar whether to keep it; what may come in is checked by siteAddr and siteTake instead.
func (a *App) siteGet(u, path string, say func(string)) {
	a.site.get.Lock()
	defer a.site.get.Unlock()
	defer func() {
		if r := recover(); r != nil {
			logf("panic in a site download: %v\n%s", r, debug.Stack())
			say("That did not work.")
		}
	}()
	addr, name, err := siteAddr(u, path)
	if err != nil {
		say(err.Error())
		return
	}
	say("Downloading " + name + ".")
	dir := filepath.Join(homeDir(), "site-downloads")
	os.RemoveAll(dir)
	os.MkdirAll(dir, 0o755)
	defer os.RemoveAll(dir)
	f := filepath.Join(dir, name)
	text := ""
	if err := download(context.Background(), addr, f, nil); err != nil {
		text = name + " did not download: " + err.Error() + "."
	} else {
		text = a.siteTake(f)
	}
	logf("site: %s: %s", name, text)
	say(text)
}

// siteTake adds one file and says how it went.
func (a *App) siteTake(p string) string {
	name := filepath.Base(p)
	info, err := readModInfo(p)
	if err != nil {
		return name + " is damaged. Download it again."
	}
	n := info.Name
	if n == "" {
		n = prettyStem("mods/" + name)
	}
	if len(info.IDs) == 0 && !info.Core {
		return name + " is not a mod for Minecraft 1.7.10, so it was not added."
	}
	var on []string
	for _, m := range a.listMods() {
		if overlap(info.IDs, m.IDs) {
			if !m.On {
				return "You already have " + m.Name + ". It is off on the Mods page."
			}
			return "You already have " + m.Name + "."
		}
		if m.On {
			on = append(on, m.IDs...)
		}
	}
	if a.test {
		return "You cannot change the status of your mods when on a testing version."
	}
	if gameRunning(a.root) {
		return "Close the game first, then download " + n + " again."
	}
	if a.busy() {
		return "The launcher is busy. Download " + n + " again when it is done."
	}
	f, err := os.Open(p)
	if err != nil {
		return n + " could not be added: " + err.Error()
	}
	defer f.Close()
	if n, err = a.addFile(name, f); err != nil {
		return name + " could not be added: " + err.Error()
	}
	s := "Added " + n + "."
	var needs []string
	for _, x := range info.Needs {
		if !overlap([]string{x}, on) && !overlap([]string{x}, info.IDs) {
			needs = append(needs, x)
		}
	}
	if len(needs) > 0 {
		s += " It also needs " + strings.Join(needs, " and ") + "."
	}
	return s
}
