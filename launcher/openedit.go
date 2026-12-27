package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// Mod config can be changed while the game is open. The game reads its files at the start, so a change counts from the
// next one. Some mods write their files again before that, with what they read. So what the file was before and what it
// should be are kept in "open-edits", and put in again if the game took them out.

var openMu sync.Mutex

func (a *App) openEdit(kind, p string) string {
	return filepath.Join(a.own("open-edits"), kind, filepath.FromSlash(p))
}

// noteOpenEdit is called when a config file was saved while the game runs.
func (a *App) noteOpenEdit(p string, was, now []byte) error {
	openMu.Lock()
	defer openMu.Unlock()
	keep := func(f string, b []byte) error {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			return err
		}
		return os.WriteFile(f, b, 0o644)
	}
	if f := a.openEdit("was", p); !exists(f) {
		if err := keep(f, was); err != nil {
			return err
		}
	}
	return keep(a.openEdit("now", p), now)
}

// forgetOpenEdit is for a file that the player took away.
func (a *App) forgetOpenEdit(p string) {
	openMu.Lock()
	defer openMu.Unlock()
	os.Remove(a.openEdit("now", p))
	os.Remove(a.openEdit("was", p))
}

// settleOpenEdits puts the player's changes back where the game wrote over them. Once it is closed, that is the end of it.
func (a *App) settleOpenEdits(closed bool) {
	openMu.Lock()
	defer openMu.Unlock()
	root := a.openEdit("now", "")
	if !exists(root) {
		return
	}
	fine := true
	filepath.WalkDir(root, func(f string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		r, _ := filepath.Rel(root, f)
		p := filepath.ToSlash(r)
		was, e1 := os.ReadFile(a.openEdit("was", p))
		mine, e2 := os.ReadFile(f)
		cur, e3 := os.ReadFile(a.disk(p))
		if e1 != nil || e2 != nil || e3 != nil && !os.IsNotExist(e3) {
			fine = false
			return nil
		}
		if bytes.Equal(cur, mine) {
			return nil
		}
		out := mine
		if keyed(p) && e3 == nil { // what else the game changed in there stays
			out, _ = mergeConfig(p, was, mine, cur)
		}
		if bytes.Equal(cur, out) {
			return nil
		}
		if err := a.confWrite(p, out); err != nil {
			logf("config changed while playing: %v", err)
			fine = false
		}
		return nil
	})
	if closed && fine {
		os.RemoveAll(a.own("open-edits"))
	}
}
