package main

import (
	"archive/zip"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// A server reads the same config folder as the game. This packs the player's, ready to put there, with a note on how.

// Files that say something about the player or their screen, and nothing about the world.
var playerFiles = regexp.MustCompile(`(?i)^config/(defaultserverlist\.cfg|options.*|defaultkeys\.txt|InvTweaks.*|iChunUtil_KeyBinds\.cfg|xaero.*|txloader/.*|Betterloadingscreen/.*|hbmConfig/hbmClient\.json|betterquesting/resources/.*|.*\.cache|(.*/)?keybinds\.json|skin(layers|port).*|.*\.(ntnh-new|bak|old|tmp)|.*_error_\d+_\d+.*)$`)

type serverConfig struct {
	Path    string   `json:"path"`
	Files   int      `json:"files"`
	Changed []string `json:"changed"` // different from the pack
	Hidden  []string `json:"hidden"`  // may hold a password
	Version string   `json:"version"`
}

func serverNote(version string, changed []string) string {
	s := `How to put this config on your server

1. Stop the server.
2. Make sure the server runs NTNH ` + version + `, the version this config came from.
3. Make a copy of the server's "config" folder, in case you want to go back.
4. Put the "config" folder from this zip into the server's main folder, the one with server.properties in it.
   If there is a "scripts" folder in this zip, put that there too.
   Let it replace the files that are there. On a rented server, use the file manager or FTP of your host.
5. Start the server.

This replaces the server's own settings with yours. Everyone who plays there should have the same config:
send them yours from Share in the NTNH Launcher.
`
	if len(changed) > 0 {
		s += "\nWhat is different from a fresh NTNH " + version + ":\n"
		for _, c := range changed {
			s += "  " + c + "\n"
		}
	}
	return strings.ReplaceAll(s, "\n", "\r\n")
}

func (a *App) serverZip(to string) (*serverConfig, error) {
	if !a.installed() {
		return nil, errors.New("NTNH is not installed yet.")
	}
	r := &serverConfig{Path: to, Changed: []string{}, Hidden: []string{}, Version: a.now().version}
	hush := a.privateIDs()
	var files []string
	root := a.game()
	err := filepath.WalkDir(a.disk("config"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		x, _ := filepath.Rel(root, p)
		rel := filepath.ToSlash(x)
		if d.IsDir() || !d.Type().IsRegular() || ownFiles.MatchString(rel) || playerFiles.MatchString(rel) || contains(graphicsFiles, rel) || mentions(rel, hush) {
			return nil
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if exists(a.disk(ntnhScript)) {
		files = append(files, ntnhScript)
	}
	sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i]) < strings.ToLower(files[j]) })
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return nil, err
	}
	tmp := to + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp)
	defer f.Close()
	z := zip.NewWriter(f)
	put := func(name string, b []byte, at time.Time) error {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: at})
		if err == nil {
			_, err = w.Write(b)
		}
		return err
	}
	for _, p := range files {
		b, err := os.ReadFile(a.disk(p))
		if err != nil {
			return nil, err
		}
		base, noBase := a.pristine(p)
		same := noBase == nil && sameConfig(p, base, b)
		if !same && len(b) < 4<<20 && looksSecret(b) && (noBase != nil || !looksSecret(base)) {
			r.Hidden = append(r.Hidden, strings.TrimPrefix(p, "config/"))
			continue
		}
		twin := strings.HasPrefix(path.Base(p), "hbm") && noBase != nil && exists(a.disk(path.Dir(p)+"/_"+path.Base(p)))
		if twin || noBase == nil && !same && (!keyed(p) || len(changedKeys(p, base, b)) > 0) {
			r.Changed = append(r.Changed, strings.TrimPrefix(p, "config/"))
		}
		at := time.Now()
		if st, err := os.Stat(a.disk(p)); err == nil {
			at = st.ModTime()
		}
		if err := put(p, b, at); err != nil {
			return nil, err
		}
		r.Files++
	}
	if err := put("How to use this.txt", []byte(serverNote(r.Version, r.Changed)), time.Now()); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return r, replaceFile(tmp, to)
}
