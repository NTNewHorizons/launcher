package main

import (
	"archive/zip"
	"compress/flate"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// World backups are plain zip files in "World backups" inside the install folder, so they can also be used without the
// launcher. The testing copy keeps its own.

const keepAuto = 3 // automatic backups per world; the ones a player makes are never removed

const autoMark = " (automatic)"

type Backup struct {
	File string    `json:"file"`
	At   time.Time `json:"at"`
	Size int64     `json:"size"`
	Auto bool      `json:"auto"`
}

type BackupSet struct {
	World string   `json:"world"` // the folder name
	Gone  bool     `json:"gone"`  // the world itself is not there any more
	List  []Backup `json:"list"`
}

func (a *App) backupDir(world ...string) string {
	d := "World backups"
	if a.test {
		d = "World backups (testing)"
	}
	return filepath.Join(append([]string{a.root, d}, world...)...)
}

var backupName = regexp.MustCompile(`^(\d{4}-\d\d-\d\d \d\d\.\d\d\.\d\d)( \(automatic\))?\.zip$`)

const backupTime = "2006-01-02 15.04.05"

func worldID(id string) bool {
	return id != "" && !strings.ContainsAny(id, `/\`) && safeRel("saves/"+id)
}

func (a *App) backupsOf(id string) []Backup {
	l, _ := os.ReadDir(a.backupDir(id))
	res := []Backup{}
	for _, e := range l {
		m := backupName.FindStringSubmatch(e.Name())
		i, err := e.Info()
		if m == nil || err != nil || !i.Mode().IsRegular() {
			continue
		}
		if at, err := time.ParseInLocation(backupTime, m[1], time.Local); err == nil {
			res = append(res, Backup{e.Name(), at, i.Size(), m[2] != ""})
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].At.After(res[j].At) })
	return res
}

func (a *App) backups() []BackupSet {
	res := []BackupSet{}
	l, _ := os.ReadDir(a.backupDir())
	for _, e := range l {
		if !e.IsDir() || !worldID(e.Name()) {
			continue
		}
		if b := a.backupsOf(e.Name()); len(b) > 0 {
			res = append(res, BackupSet{e.Name(), !exists(a.disk("saves/" + e.Name() + "/level.dat")), b})
		}
	}
	return res
}

// changedSince tells whether anything in a world was written after its newest backup.
func changedSince(dir string, t time.Time) (yes bool) {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if i, err := d.Info(); err == nil && !d.IsDir() && i.ModTime().After(t) {
			yes = true
			return filepath.SkipAll
		}
		return nil
	})
	return
}

// due lists the worlds that an automatic backup would copy now, and their size.
func (a *App) due() (ids []string, size int64) {
	for _, w := range a.worlds() {
		if b := a.backupsOf(w.ID); len(b) > 0 && !changedSince(a.disk("saves/"+w.ID), b[0].At) {
			continue
		}
		ids, size = append(ids, w.ID), size+w.Size
	}
	return
}

const spare = 300 << 20 // left free on the drive

// backup copies one world into a zip. Nothing is in place until it is complete.
func (a *App) backup(ctx context.Context, t *Task, id string, auto bool, keep ...string) (string, error) {
	from := a.disk("saves/" + id)
	if !worldID(id) || !exists(filepath.Join(from, "level.dat")) {
		return "", errors.New("That world is gone.")
	}
	if gameRunning(a.root) {
		return "", errors.New("Close Minecraft first, so the world is saved in one piece.")
	}
	size := dirSize(from)
	if free := freeSpace(a.root); free > 0 && free < size+spare {
		return "", fmt.Errorf("There is not enough free space to back up %s. It needs %d MB.", id, (size+spare)>>20)
	}
	if err := os.MkdirAll(a.backupDir(id), 0o755); err != nil {
		return "", err
	}
	at := time.Now()
	if last := a.newestBackup(id); !at.After(last.Add(time.Second)) && at.After(last.Add(-time.Minute)) {
		at = last.Add(time.Second) // names go by the second, and the newest one must stay the newest
	}
	name := at.Format(backupTime) + ".zip"
	if auto {
		name = at.Format(backupTime) + autoMark + ".zip"
	}
	t.Stage("Backing up "+id, "bytes", size)
	tmp := a.backupDir(id, "unfinished.part")
	defer os.Remove(tmp)
	if err := zipFolder(ctx, from, tmp, id, t.Add); err != nil {
		return "", err
	}
	if err := replaceFile(tmp, a.backupDir(id, name)); err != nil {
		return "", err
	}
	if auto {
		a.dropOld(id, keep)
	}
	return name, nil
}

func (a *App) dropOld(id string, keep []string) {
	n := 0
	for _, b := range a.backupsOf(id) {
		if !b.Auto {
			continue
		}
		if n++; n > keepAuto && !contains(keep, b.File) {
			os.Remove(a.backupDir(id, b.File))
		}
	}
}

func zipFolder(ctx context.Context, from, to, top string, add func(int64)) error {
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	err = filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r, err := filepath.Rel(from, p)
		if err != nil || r == "." || r == "session.lock" {
			return err
		}
		name := top + "/" + filepath.ToSlash(r)
		if d.IsDir() {
			_, err := z.Create(name + "/")
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: i.ModTime()}
		w, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(w, io.TeeReader(in, counter(add)))
		return err
	})
	if err == nil {
		err = z.Close()
	}
	if err == nil {
		err = f.Close()
	}
	return err
}

type counter func(int64)

func (c counter) Write(b []byte) (int, error) { c(int64(len(b))); return len(b), nil }

// backupAll runs before the pack changes. A world that did not change since its last backup is skipped.
func (a *App) backupAll(ctx context.Context, t *Task) error {
	if a.test || a.st.Settings.NoBackup {
		return nil
	}
	ids, _ := a.due()
	for _, id := range ids {
		if _, err := a.backup(ctx, t, id, true); err != nil {
			return err
		}
	}
	return nil
}

// undoVersion is the pack version that undoing the last change goes back to.
func (a *App) undoVersion() string {
	var j journal
	if readJSON(filepath.Join(a.own("undo"), "done.json"), &j) != nil {
		return a.now().version
	}
	return j.State.PackVersion
}

// restore puts a backup back, as the world itself or as a second world next to it.
func (a *App) restore(ctx context.Context, t *Task, id, file string, copy bool) (any, error) {
	p := a.backupDir(id, file)
	if !worldID(id) || !backupName.MatchString(file) || !exists(p) {
		return nil, errors.New("That backup is gone.")
	}
	if gameRunning(a.root) {
		return nil, errors.New("Close Minecraft first.")
	}
	z, err := zip.OpenReader(p)
	if err != nil {
		return nil, errors.New("This backup is damaged and cannot be used.")
	}
	defer z.Close()
	var size int64
	top := ""
	for _, f := range z.File {
		n := strings.TrimSuffix(f.Name, "/")
		x, _, _ := strings.Cut(n, "/")
		if !safeRel(n) || top != "" && x != top {
			return nil, errors.New("This backup is not one of the launcher's own.")
		}
		top = x
		size += int64(f.UncompressedSize64)
	}
	to := a.disk("saves/" + id)
	there := exists(filepath.Join(to, "level.dat"))
	if free := freeSpace(a.root); free > 0 && free < size+spare {
		return nil, fmt.Errorf("There is not enough free space. It needs %d MB.", (size+spare)>>20)
	}
	if there && !copy && changedSince(to, a.newestBackup(id)) {
		if _, err := a.backup(ctx, t, id, true, file); err != nil { // so that this can be taken back as well
			return nil, err
		}
	}
	t.Stage("Putting "+id+" back", "bytes", size)
	tmp := a.own("staging-world")
	os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	for _, f := range z.File {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		_, r, _ := strings.Cut(f.Name, "/")
		d := filepath.Join(tmp, filepath.FromSlash(r))
		if strings.HasSuffix(f.Name, "/") {
			if err := os.MkdirAll(d, 0o755); err != nil {
				return nil, err
			}
			continue
		}
		if err := unzipFile(f, d, t.Add); err != nil {
			return nil, err
		}
	}
	if !exists(filepath.Join(tmp, "level.dat")) {
		return nil, errors.New("This backup does not hold a world.")
	}
	name := id
	if copy {
		for i := 2; exists(a.disk("saves/" + name)); i++ {
			name = fmt.Sprintf("%s (%d)", id, i)
		}
		return map[string]string{"name": name}, moveFile(tmp, a.disk("saves/"+name))
	}
	t.mu.Lock()
	t.noStop = true
	t.mu.Unlock()
	old := a.own("staging-old-world")
	os.RemoveAll(old)
	if err := os.WriteFile(a.own("restoring"), []byte(id), 0o644); err != nil {
		return nil, err
	}
	defer os.Remove(a.own("restoring"))
	if exists(to) {
		if err := moveFile(to, old); err != nil {
			return nil, err
		}
	}
	if err := moveFile(tmp, to); err != nil {
		if exists(old) {
			moveFile(old, to)
		}
		return nil, err
	}
	os.RemoveAll(old)
	now := time.Now()
	os.Chtimes(filepath.Join(to, "level.dat"), now, now) // it is not what the newest backup holds
	return map[string]string{"name": id}, nil
}

func (a *App) newestBackup(id string) time.Time {
	if b := a.backupsOf(id); len(b) > 0 {
		return b[0].At
	}
	return time.Time{}
}

func unzipFile(f *zip.File, to string, add func(int64)) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	o, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(o, io.TeeReader(r, counter(add)))
	if e := o.Close(); err == nil {
		err = e
	}
	if err == nil {
		os.Chtimes(to, f.Modified, f.Modified)
	}
	return err
}

// returnWorld puts a world back that was moved aside when the launcher was cut off in the middle of a restore.
func (a *App) returnWorld() {
	old := a.own("staging-old-world")
	if a.root == "" || !exists(old) {
		return
	}
	b, _ := os.ReadFile(a.own("restoring"))
	if id := string(b); worldID(id) && !exists(a.disk("saves/"+id)) {
		if err := moveFile(old, a.disk("saves/"+id)); err != nil {
			logf("world: %v", err)
		}
		return
	}
	os.RemoveAll(old)
}

func (a *App) backupRoutes(m map[string]apiFunc) {
	m["backups"] = func(r *http.Request, in func(any) error) (any, error) {
		ids, size := a.due()
		return map[string]any{"list": a.backups(), "due": len(ids), "size": size, "free": freeSpace(a.root), "undo": a.undoVersion() != a.now().version}, nil
	}
	type which struct {
		World, File string
		Copy        bool
	}
	get := func(in func(any) error) (q which, err error) {
		if err = in(&q); err == nil && !a.installed() {
			err = errors.New("NTNH is not installed yet.")
		}
		return
	}
	m["backup/make"] = func(r *http.Request, in func(any) error) (any, error) {
		q, err := get(in)
		if err != nil {
			return nil, err
		}
		return nil, a.start("backup", "Backing up a world", func(ctx context.Context, t *Task) (any, error) {
			_, err := a.backup(ctx, t, q.World, false)
			return map[string]string{"name": q.World}, err
		})
	}
	m["backup/restore"] = func(r *http.Request, in func(any) error) (any, error) {
		q, err := get(in)
		if err != nil {
			return nil, err
		}
		return nil, a.start("restore", "Restoring a world", func(ctx context.Context, t *Task) (any, error) {
			return a.restore(ctx, t, q.World, q.File, q.Copy)
		})
	}
	m["backup/delete"] = func(r *http.Request, in func(any) error) (any, error) {
		q, err := get(in)
		if err != nil {
			return nil, err
		}
		if a.busy() {
			return nil, errors.New("Something else is still in progress. Let it finish first.")
		}
		if !worldID(q.World) || !backupName.MatchString(q.File) {
			return nil, errors.New("That backup is gone.")
		}
		err = os.Remove(a.backupDir(q.World, q.File))
		os.Remove(a.backupDir(q.World)) // only goes when it is empty
		return nil, err
	}
}
