package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Place is a folder the player picked to install into.
type Place struct {
	Path  string `json:"path"`
	Free  int64  `json:"free"`
	Found bool   `json:"found"` // a finished install is already there, and will be used
}

// placeFor turns the picked folder into the one to install in, and checks that the game can run from it. A folder that
// already holds other things gets a folder of its own inside, so nothing is mixed up.
func placeFor(p string) (*Place, error) {
	p = filepath.Clean(strings.TrimSpace(p))
	if !filepath.IsAbs(p) || !localFolder(p) {
		return nil, errors.New("Pick a folder on a drive of this computer.")
	}
	mine := func(d string) bool { return exists(filepath.Join(d, "launcher", "state.json")) }
	if l, err := os.ReadDir(p); !mine(p) && !strings.EqualFold(filepath.Base(p), appName) && (err == nil && len(l) > 0 || filepath.Dir(p) == p) {
		p = filepath.Join(p, appName)
	}
	if strings.ContainsAny(p, "!"+string(filepath.ListSeparator)) || strings.Contains(p, ";") {
		return nil, errors.New("Minecraft does not start from a folder with !, ; or : in its name. Pick another one.")
	}
	if runtime.GOOS == "windows" && len([]rune(p)) > 85 { // the pack's own files are up to 170 more, and Windows stops at 260
		return nil, errors.New("That folder is too deep. Windows limits how long a path can be, so pick one closer to the drive.")
	}
	if sys := os.Getenv("SystemRoot"); sys != "" && inside(p, sys) {
		return nil, errors.New("That folder belongs to Windows. Pick another one.")
	}
	for _, k := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if d := os.Getenv(k); d != "" && inside(p, d) {
			return nil, errors.New("OneDrive would upload the whole game and lock its files while you play. Pick a folder outside OneDrive.")
		}
	}
	// Whether files can be made there is only certain after trying. The first folder that exists decides.
	at := p
	for !exists(at) && filepath.Dir(at) != at {
		at = filepath.Dir(at)
	}
	if !canWrite(at, at != p) {
		return nil, errors.New("The launcher is not allowed to write there. Pick another folder.")
	}
	var st State
	return &Place{p, freeSpace(p), readJSON(filepath.Join(p, "launcher", "state.json"), &st) == nil && st.PackVersion != ""}, nil
}

// canWrite tries to make a file in a folder. With sub it does so in a new folder inside: at the top of a drive, Windows
// lets players make folders but no files.
func canWrite(dir string, sub bool) bool {
	if sub {
		d, err := os.MkdirTemp(dir, "ntnh-test-*")
		if err != nil {
			return false
		}
		defer os.Remove(d)
		dir = d
	}
	f, err := os.CreateTemp(dir, "ntnh-test-*")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}

func inside(p, dir string) bool {
	p, dir = strings.ToLower(filepath.Clean(p)), strings.ToLower(filepath.Clean(dir))
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}
