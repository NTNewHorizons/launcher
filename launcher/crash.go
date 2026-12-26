package main

import (
	"archive/zip"
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The crash helper reads the newest crash report and says in plain words what it points at. It names suspects, not
// culprits: a report shows where the game broke, which is not always the mod that caused it.

type Suspect struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Kind string `json:"kind"`
}

type CrashHelp struct {
	Found  bool      `json:"found"`
	Title  string    `json:"title"`
	Text   []string  `json:"text"`
	Mods   []Suspect `json:"mods"`
	Memory bool      `json:"memory"` // more memory can help
	File   string    `json:"file"`
	At     time.Time `json:"at"`
	Copy   string    `json:"copy"` // short enough for one Discord message
}

func (a *App) crashFile(since time.Time) (p string, at time.Time) {
	for _, g := range []string{"crash-reports/*.txt", "hs_err_pid*.log"} {
		l, _ := filepath.Glob(filepath.Join(globEscape(a.game()), filepath.FromSlash(g)))
		for _, f := range l {
			if st, err := os.Stat(f); err == nil && st.ModTime().After(at) && !st.ModTime().Before(since) {
				p, at = f, st.ModTime()
			}
		}
	}
	return
}

func globEscape(s string) string {
	return strings.NewReplacer("[", "[[]", "*", "[*]", "?", "[?]").Replace(s)
}

// head reads the part of a report before the log that some mods append to it.
func head(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 1<<20))
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func tail(p string, n int64) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > n {
		f.Seek(-n, io.SeekEnd)
	}
	b, _ := io.ReadAll(io.LimitReader(f, n))
	return string(b)
}

var (
	frameRe   = regexp.MustCompile(`^\s*at ([\w$.]+)\.([\w$<>]+)\(`)
	mixinRe   = regexp.MustCompile(`\$[a-z]{3}\d{3}\$([\w\-]+?)\$`)
	suspectRe = regexp.MustCompile(`(?m)^\s*Suspected Mods?: (.+)$`)
	suspectID = regexp.MustCompile(`\(([^()]+)\)(?:,|$)`)
	detailRe  = func(k string) *regexp.Regexp { return regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(k) + `: (.+)$`) }
	driverRe  = regexp.MustCompile(`(?i)\[?(ig[a-z0-9]*icd\w*|ig\d\w*|nvoglv\w*|atio\w*|aticfx\w*|amdvlk\w*|amdxx\w*|libGLX?_nvidia\S*|iris_dri\S*|radeonsi_dri\S*|libgallium\S*)`)
)

func detail(s, k string) string {
	if m := detailRe(k).FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func (a *App) crashHelp(since time.Time) *CrashHelp {
	p, at := a.crashFile(since)
	if p == "" {
		// Without a report the end of the game's log is all there is.
		p = a.disk("logs/fml-client-latest.log")
		if !exists(p) {
			p = a.disk("logs/latest.log")
		}
		st, err := os.Stat(p)
		if err != nil || st.ModTime().Before(since) {
			return &CrashHelp{Title: "No crash report found", Text: []string{"The game did not write a report. If it closed while loading, try again once, then ask on the NTNH Discord."}, Mods: []Suspect{}}
		}
		h := a.readCrash(tail(p, 256<<10), true)
		h.File, h.At = p, st.ModTime()
		return h
	}
	h := a.readCrash(head(p), false)
	h.Found, h.File, h.At = true, p, at
	return h
}

func (a *App) readCrash(s string, log bool) *CrashHelp {
	h := &CrashHelp{Mods: []Suspect{}}
	say := func(l ...string) { h.Text = append(h.Text, l...) }
	what := detail(s, "Description")
	top, _, _ := strings.Cut(s, "A detailed walkthrough of the error")
	if log {
		top = s
	}
	has := func(l ...string) bool {
		for _, x := range l {
			if strings.Contains(top, x) {
				return true
			}
		}
		return false
	}
	var frames []string // class names, innermost cause first
	for _, part := range reversed(strings.Split(top, "Caused by: ")) {
		sc := bufio.NewScanner(strings.NewReader(part))
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			if m := frameRe.FindStringSubmatch(sc.Text()); m != nil && len(frames) < 400 {
				if x := mixinRe.FindStringSubmatch(m[2]); x != nil {
					frames = append(frames, "mixin:"+x[1])
				}
				frames = append(frames, m[1])
			}
		}
	}
	native := strings.Contains(s, "A fatal error has been detected by the Java Runtime Environment")
	switch {
	case has("java.lang.OutOfMemoryError: unable to create", "java.lang.OutOfMemoryError: Unable to create"):
		h.Title = "The computer ran out of room for the game"
		say("Close other programs and try again. Setting the game's memory a bit lower in Settings can help here.")
	case has("java.lang.OutOfMemoryError"), native && strings.Contains(s, "insufficient memory"):
		h.Title, h.Memory = "The game ran out of memory", true
		if native {
			h.Memory = false
			say("The computer itself had no memory left. Close other programs, or set the game's memory lower in Settings.")
		} else {
			say("It could use " + gbText(a.st.Settings.RAM) + ". Give it more in Settings, or turn on Low-end PC mode there.")
		}
	case has("Pixel format not accelerated", "Could not create context", "No OpenGL context"), native && driverRe.MatchString(problemFrame(s)):
		h.Title = "It broke in the graphics driver"
		say("Update the driver of your graphics card from the website of its maker (NVIDIA, AMD or Intel), then restart the computer.", "If you use a shader, turn it off to see if that is it.")
	case has("MissingModsException"):
		h.Title = "A mod is missing something it needs"
		say("One of your mods does not work without another mod. If you added a mod, turn it off or add what it asks for.")
	case has("DuplicateModsFoundException"):
		h.Title = "The same mod is in there twice"
		say("Look in Mods for a mod you added that the pack already has, and remove yours.")
	case native:
		h.Title = "Java itself stopped"
		say("This is often a graphics driver or a program that hooks into games, such as an overlay. Close those and try again.")
		if f := problemFrame(s); f != "" {
			say("It broke in: " + f)
		}
	default:
		var sure bool
		h.Mods, sure = a.suspects(s, frames)
		switch {
		case len(h.Mods) == 0:
			h.Title = "No single mod stands out"
			say("The report does not point at one mod. If it happens again in the same way, send the report to someone who can help.")
		case len(h.Mods) == 1 && !sure:
			h.Title = "It may have to do with " + h.Mods[0].Name
			say("The report only shows that this mod changed the part of the game that broke, so it is a guess.")
		case len(h.Mods) == 1:
			h.Title = "It most likely has to do with " + h.Mods[0].Name
		default:
			h.Title = "A few mods could be behind this"
		}
		if e := detail(s, "Entity Name"); e != "" && strings.HasPrefix(what, "Ticking") {
			say("It happened to a creature or object called "+strings.TrimSuffix(strings.TrimPrefix(e, "entity."), ".name")+place(s, "Entity's Exact location")+".", "If it crashes every time you load that world, put back a backup of it in Worlds and servers.")
		} else if strings.HasPrefix(what, "Ticking") {
			say("It happened at a block in the world"+place(s, "Block location")+".", "If it crashes every time you load that world, put back a backup of it in Worlds and servers.")
		}
		if has("NoSuchMethodError", "NoSuchFieldError", "NoClassDefFoundError", "ClassNotFoundException", "AbstractMethodError") {
			say("Two mods do not fit together, which usually means one of them is the wrong version.")
		}
		for _, m := range h.Mods {
			if m.Kind != "pack" {
				say("You added or changed " + m.Name + " yourself, so try without it first.")
				break
			}
		}
	}
	h.Copy = a.crashText(h, s, top, what, log)
	return h
}

func gbText(mb int) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(mb)/1024), ".0") + " GB"
}

func reversed(l []string) []string {
	r := make([]string, len(l))
	for i, x := range l {
		r[len(l)-1-i] = x
	}
	return r
}

func place(s, k string) string {
	v := detail(s, k)
	if v == "" {
		return ""
	}
	if _, x, ok := strings.Cut(v, "World: ("); ok {
		v, _, _ = strings.Cut(x, ")")
	}
	return " at " + strings.ReplaceAll(strings.ReplaceAll(v, ", ", ","), ",", ", ")
}

func problemFrame(s string) string {
	_, x, ok := strings.Cut(s, "# Problematic frame:\n# ")
	if !ok {
		return ""
	}
	l, _, _ := strings.Cut(x, "\n")
	return strings.TrimSpace(l)
}

// These belong to the game, Java or the tools every mod uses.
var notMods = regexp.MustCompile(`^(java|javax|sun|jdk|com\.sun|net\.minecraft|net\.minecraftforge|cpw\.mods|org\.lwjgl|org\.lwjglx|org\.spongepowered|com\.google|io\.netty|org\.apache|com\.mojang|scala|kotlin|paulscode|gnu|it\.unimi|me\.eigenraven\.lwjgl3ify)\.`)

// suspects names up to three mods. sure is false when the only sign is that a mod changed the game's own code there.
func (a *App) suspects(s string, frames []string) (l []Suspect, sure bool) {
	res := []Suspect{}
	mods := a.listMods()
	add := func(m *Mod) {
		for _, x := range res {
			if x.Path == m.Path {
				return
			}
		}
		if len(res) < 3 && m.Kind != "launcher" {
			res = append(res, Suspect{m.Name, m.Path, m.Kind})
		}
	}
	byID := func(id string) {
		for _, m := range mods {
			for _, x := range m.IDs {
				if m.On && strings.EqualFold(x, id) {
					add(m)
					return
				}
			}
		}
	}
	if m := suspectRe.FindStringSubmatch(s); m != nil { // the pack has a mod that looks for this while the game still runs
		for _, x := range suspectID.FindAllStringSubmatch(m[1], -1) {
			byID(x[1])
		}
	}
	if len(res) > 0 {
		return res, true
	}
	want := []string{}
	for _, f := range frames {
		if strings.HasPrefix(f, "mixin:") || !notMods.MatchString(f+".") && strings.Contains(f, ".") {
			if !contains(want, f) && len(want) < 40 {
				want = append(want, f)
			}
		}
	}
	if len(want) == 0 {
		return res, false
	}
	owner := map[string]*Mod{}
	for _, m := range mods {
		if !m.On {
			continue
		}
		z, err := zip.OpenReader(a.disk(m.Path))
		if err != nil {
			continue
		}
		in := map[string]bool{}
		for _, f := range z.File {
			in[f.Name] = true
		}
		z.Close()
		for _, f := range want {
			if owner[f] == nil && in[strings.ReplaceAll(f, ".", "/")+".class"] {
				owner[f] = m
			}
		}
	}
	for _, f := range want {
		if id, ok := strings.CutPrefix(f, "mixin:"); ok {
			byID(id)
		} else if owner[f] != nil {
			add(owner[f])
			sure = true
		}
	}
	return res, sure
}

var homeRe = regexp.MustCompile(`(?i)([A-Z]:\\+Users\\+|/home/|/Users/)[^\\/\s"']+`)

// crashText is for a Discord message: no player names, no places in the world and no folder of the player.
func (a *App) crashText(h *CrashHelp, s, top, what string, log bool) string {
	var b strings.Builder
	n := a.now()
	fmt.Fprintf(&b, "**NTNH %s crashed** (launcher %s)\n%s\n", n.version, launcherVersion, h.Title)
	if len(h.Mods) > 0 {
		var l []string
		for _, m := range h.Mods {
			l = append(l, m.Name)
		}
		b.WriteString("Suspects: " + strings.Join(l, ", ") + "\n")
	}
	for _, k := range []string{"Java Version", "Operating System", "Memory"} {
		if v := detail(s, k); v != "" {
			b.WriteString(k + ": " + clip(v, 110) + "\n")
		}
	}
	b.WriteString("```\n")
	if what != "" {
		b.WriteString(what + "\n")
	}
	lines := strings.Split(top, "\n")
	if log {
		lines = lines[max(0, len(lines)-14):]
	}
	from := !log
	for _, l := range lines {
		if from { // skip the heading of the report
			if from = !strings.Contains(l, "Exception") && !strings.Contains(l, "Error") && !strings.HasPrefix(l, "#"); from {
				continue
			}
		}
		if strings.TrimSpace(l) == "" {
			continue
		}
		l = clip(strings.ReplaceAll(homeRe.ReplaceAllString(l, "${1}player"), "```", ""), 200)
		if b.Len()+len(l) > 1780 {
			break
		}
		b.WriteString(l + "\n")
	}
	b.WriteString("```")
	return b.String()
}

func (a *App) crashRoutes(m map[string]apiFunc) {
	m["crash/help"] = func(r *http.Request, in func(any) error) (any, error) {
		if !a.installed() {
			return nil, errors.New("NTNH is not installed yet.")
		}
		return a.crashHelp(time.Time{}), nil
	}
	m["crash/open"] = func(r *http.Request, in func(any) error) (any, error) {
		if h := a.crashHelp(time.Time{}); h.File != "" {
			openPath(h.File)
			return nil, nil
		}
		return nil, errors.New("There is no crash report.")
	}
}
