package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Modern Java: the mod LWJGL3ify runs the game on a newer Java, which is smoother. The launcher brings the version that
// was played with NTNH, and Settings can turn it off.
var modernMod = Source{
	Path:   "mods/lwjgl3ify-3.1.3.jar",
	URL:    "https://github.com/GTNewHorizons/lwjgl3ify/releases/download/3.1.3/lwjgl3ify-3.1.3.jar",
	SHA256: "45a20365c4675a0dbfede1e99540e60350167a34c467a8a96aa913224e074a87",
}

func isModern(p string) bool { return strings.HasPrefix(strings.ToLower(stem(p)), "lwjgl3ify") }

func (a *App) wantModern() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.st.Settings.Modern == nil || *a.st.Settings.Modern
}

// modernFiles lists the copies in the mods folder, newest first.
func (a *App) modernFiles() (on, off []string) {
	for p, o := range a.scan() {
		if !isModern(p) {
			continue
		}
		if o {
			on = append(on, p)
		} else {
			off = append(off, p)
		}
	}
	for _, l := range [][]string{on, off} {
		sort.Slice(l, func(i, j int) bool { return newer(stem(l[i]), stem(l[j])) })
	}
	return
}

// keepChoice respects someone who had switched the mod off before the setting existed.
func (a *App) keepChoice() {
	if !a.installed() || a.st.Settings.Modern != nil {
		return
	}
	if on, off := a.modernFiles(); len(on) == 0 && len(off) > 0 {
		no := false
		a.st.Settings.Modern = &no
	}
}

func (a *App) setModern(on bool) error {
	a.mu.Lock()
	a.st.Settings.Modern = &on
	err := a.save()
	a.mu.Unlock()
	return err
}

// ensureModern brings the mods folder in line with the setting.
func (a *App) ensureModern(ctx context.Context, t *Task) error {
	on, off := a.modernFiles()
	keep := 0
	if a.wantModern() {
		keep = 1
	}
	for i, p := range on {
		if i >= keep {
			if err := a.setMod(p, false); err != nil {
				return err
			}
		}
	}
	if keep == 0 || len(on) > 0 {
		return nil
	}
	if len(off) > 0 {
		return a.setMod(off[0], true)
	}
	t.Stage("Getting LWJGL3ify", "bytes", 0)
	src := modernMod
	tmp, _, err := a.fetchMod(ctx, t, &src)
	if err != nil {
		return err
	}
	return moveFile(tmp, a.disk(modernMod.Path))
}

// readyModern also fetches the Java it needs. Without that Java the mod goes off again, so the game can always start.
func (a *App) readyModern(ctx context.Context, t *Task) error {
	if err := a.ensureModern(ctx, t); err != nil || !a.modernJava() {
		return err
	}
	err := a.ensureModernJava(ctx, t)
	if err != nil {
		on, _ := a.modernFiles()
		for _, p := range on {
			a.setMod(p, false)
		}
		a.setModern(true) // off for this time only; without this it would look like the player's choice next time
	}
	return err
}

var threadedLoading = regexp.MustCompile(`(?m)^(\s*B:threadedRendering=)true`)

// calmLoading: the loading screen can draw from a second thread, which has crashed the start on modern Java with an AMD card.
// Done once per pack version, so a player who turns it back on is left alone.
func (a *App) calmLoading() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.st.CalmLoading == a.st.PackVersion {
		return
	}
	p := "config/Betterloadingscreen/betterloadingscreen.cfg"
	b, err := os.ReadFile(a.disk(p))
	if err != nil {
		return
	}
	if n := threadedLoading.ReplaceAll(b, []byte("${1}false")); !bytes.Equal(n, b) && a.confWrite(p, n) != nil {
		return
	}
	a.st.CalmLoading = a.st.PackVersion
	a.save()
}

var customIcon = regexp.MustCompile(`(?m)^(\s*B:loadCustomIcon=)(true|false)`)

// windowIcon: "It's the little things" sets the window icon from the game's own thread. With LWJGL3ify the window belongs
// to another thread, which only looks at its messages when the game asks it to, so that waits forever, at 27% every
// time. With modern Java the helper mod sets the same icon from the right thread, and this mod's own way is off.
func (a *App) windowIcon(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if on && !a.st.IconOff {
		return // only undo what was done here
	}
	p := "config/itlt.cfg"
	b, err := os.ReadFile(a.disk(p))
	if err != nil {
		return
	}
	n := customIcon.ReplaceAll(b, []byte("${1}"+strconv.FormatBool(on)))
	if !bytes.Equal(n, b) {
		if err := a.confWrite(p, n); err != nil {
			logf("window icon: %v", err)
			return
		}
	} else if own, _ := a.pristine(p); !on && !bytes.Contains(own, []byte("B:loadCustomIcon=true")) {
		return // the player or the pack had it off already
	}
	a.st.IconOff = !on
	a.save()
}

// logEnd is how far the game's log reached before this start; several games write to one file.
func (a *App) logEnd() int64 {
	if st, err := os.Stat(a.disk("logs/latest.log")); err == nil {
		return st.Size()
	}
	return 0
}

// closedBadly tells whether the game that just ended never said goodbye in its log.
func (a *App) closedBadly(since time.Time, from int64) bool {
	f, err := os.Open(a.disk("logs/latest.log"))
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.ModTime().Before(since) {
		return false
	}
	if st.Size() < from {
		from = 0 // a new day started a new file
	}
	f.Seek(max(from, st.Size()-4<<20), io.SeekStart)
	b, _ := io.ReadAll(f)
	return !bytes.Contains(b, []byte("]: Stopping!"))
}
