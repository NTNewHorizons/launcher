package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The launcher keeps itself up to date from its own page on GitHub. It only ever offers: an old launcher keeps working.

const launcherRepo = "NTNewHorizons/launcher"

// NewLauncher is a launcher on GitHub that is newer than this one.
type NewLauncher struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	URL     string `json:"url"`
	Self    bool   `json:"self"` // it can be put in place from here; otherwise the player downloads it
	size    int64
	sum     string
}

type selfCache struct {
	mu sync.Mutex
	at time.Time
	n  *NewLauncher
}

// launcherFile is what each release holds for this system, and the program inside it.
func launcherFile() (asset, inside string) {
	switch runtime.GOOS {
	case "darwin":
		return "NTNH_Launcher-Mac.zip", ""
	case "windows":
		return "NTNH-Launcher-Windows.zip", appName + ".exe"
	}
	return "NTNH_Launcher-Linux.tar.gz", "ntnh-launcher"
}

// newLauncher asks GitHub for the newest finished release. Pre-releases are never offered.
func (a *App) newLauncher(ctx context.Context) (*NewLauncher, error) {
	c := &a.self
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < 10*time.Minute {
		return c.n, nil
	}
	var r struct {
		Tag    string `json:"tag_name"`
		Body   string `json:"body"`
		Assets []struct {
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := getJSON(ctx, "https://api.github.com/repos/"+launcherRepo+"/releases/latest", &r); err != nil {
		return nil, err
	}
	c.at, c.n = time.Now(), nil
	v := strings.TrimPrefix(r.Tag, "v")
	if !newer(v, launcherVersion) {
		return nil, nil
	}
	asset, inside := launcherFile()
	for _, s := range r.Assets {
		if s.Name != asset || !strings.HasPrefix(s.URL, "https://github.com/"+launcherRepo+"/releases/download/") {
			continue
		}
		sum, ok := strings.CutPrefix(s.Digest, "sha256:")
		exe, err := os.Executable()
		c.n = &NewLauncher{Version: v, Notes: r.Body, URL: s.URL, size: s.Size, sum: sum,
			Self: inside != "" && ok && len(sum) == 64 && err == nil && canWrite(filepath.Dir(exe), false)}
	}
	return c.n, nil // nothing to offer until the build for this system is there
}

// installedLauncher is the copy that the shortcuts start.
func (a *App) installedLauncher() string {
	if !a.installed() || runtime.GOOS == "darwin" {
		return ""
	}
	n := appName
	if runtime.GOOS == "windows" {
		n += ".exe"
	}
	return filepath.Join(a.now().root, n)
}

func (a *App) updateSelf(ctx context.Context, t *Task) (any, error) {
	n, err := a.newLauncher(ctx)
	if err != nil {
		return nil, err
	}
	if n == nil || !n.Self {
		return nil, errors.New("There is no newer launcher to put in place.")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if p, e := filepath.EvalSymlinks(exe); e == nil {
		exe = p
	}
	dir := filepath.Join(homeDir(), "update")
	os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	t.Stage("Downloading launcher "+n.Version, "bytes", n.size)
	pack, fresh := filepath.Join(dir, "download"), filepath.Join(dir, "launcher")
	if err := download(ctx, n.URL, pack, t.Add); err != nil {
		return nil, err
	}
	if err := checkSum(pack, n.sum); err != nil {
		return nil, err
	}
	_, inside := launcherFile()
	if err := takeOut(pack, inside, fresh); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	t.mu.Lock()
	t.noStop = true
	t.mu.Unlock()
	t.Stage("Opening the new launcher", "", 0)
	back, err := putLauncher(fresh, exe)
	if err != nil {
		return nil, err
	}
	c := exec.Command(exe, afterUpdate, strconv.Itoa(os.Getpid()))
	c.Dir = filepath.Dir(exe)
	if err := c.Start(); err != nil {
		back()
		return nil, errors.New("The new launcher did not start, so the old one was put back. " + err.Error())
	}
	c.Process.Release()
	if to := a.installedLauncher(); to != "" && !sameFile(to, exe) && exists(to) {
		if _, err := putLauncher(fresh, to); err != nil {
			logf("installed launcher: %v", err)
		}
	}
	if u := uninstaller(); u != "" && a.installed() {
		if f := filepath.Join(dir, u); takeOut(pack, u, f) == nil {
			if err := copyFile(f, filepath.Join(a.now().root, u)); err != nil {
				logf("uninstaller: %v", err)
			}
			os.Chmod(filepath.Join(a.now().root, u), 0o755)
		}
	}
	logf("updated to launcher %s", n.Version)
	time.AfterFunc(300*time.Millisecond, a.win.close)
	time.AfterFunc(6*time.Second, func() { os.Exit(0) })
	return map[string]string{"version": n.Version}, nil
}

func checkSum(p, want string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	s := sha256.New()
	if _, err := io.Copy(s, f); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(s.Sum(nil)), want) {
		return errors.New("The download is damaged. Try again.")
	}
	return nil
}

const maxLauncher = 200 << 20

// takeOut writes the one program inside a release to a file.
func takeOut(pack, name, to string) error {
	save := func(r io.Reader) error {
		f, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, io.LimitReader(r, maxLauncher+1))
		if e := f.Close(); err == nil {
			err = e
		}
		if err == nil && (n > maxLauncher || n < 1<<20) {
			err = errors.New("the download does not hold a launcher")
		}
		return err
	}
	if isGzip(pack) {
		f, err := os.Open(pack)
		if err != nil {
			return err
		}
		defer f.Close()
		g, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		for r := tar.NewReader(g); ; {
			h, err := r.Next()
			if err == io.EOF {
				return errors.New("the download does not hold a launcher")
			}
			if err != nil {
				return err
			}
			if h.Name == name && h.Typeflag == tar.TypeReg {
				return save(r)
			}
		}
	}
	z, err := zip.OpenReader(pack)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name == name {
			r, err := f.Open()
			if err != nil {
				return err
			}
			defer r.Close()
			return save(r)
		}
	}
	return errors.New("the download does not hold a launcher")
}

const oldLauncher = ".old-launcher"

// putLauncher puts a program in place of one that may be running. A running program can be renamed, but not written to.
func putLauncher(from, to string) (back func(), err error) {
	next := to + ".new"
	if err := copyFile(from, next); err != nil {
		os.Remove(next)
		return nil, err
	}
	os.Chmod(next, 0o755)
	old := to + oldLauncher
	if os.Remove(old); exists(old) { // still running
		old = to + "." + strconv.FormatInt(time.Now().Unix(), 36) + oldLauncher
	}
	had := exists(to)
	if had {
		if err := replaceFile(to, old); err != nil {
			os.Remove(next)
			return nil, err
		}
	}
	back = func() {
		os.Remove(to)
		if had {
			if err := replaceFile(old, to); err != nil {
				logf("put the launcher back: %v", err)
			}
		}
	}
	if err := replaceFile(next, to); err != nil {
		back()
		os.Remove(next)
		return nil, err
	}
	return back, nil
}

// uninstaller is the program that comes with the launcher in each download, and belongs in the install folder.
func uninstaller() string {
	switch runtime.GOOS {
	case "windows":
		return "Uninstall.exe"
	case "darwin":
		return "" // an app of its own, which stays where the player puts it
	}
	return "uninstall"
}

// bringUninstaller copies the one next to this launcher into the install folder.
func bringUninstaller(root string) {
	exe, err := os.Executable()
	n := uninstaller()
	if err != nil || n == "" {
		return
	}
	from, to := filepath.Join(filepath.Dir(exe), n), filepath.Join(root, n)
	if !exists(from) || sameFile(from, to) {
		return
	}
	if err := copyFile(from, to); err != nil {
		logf("uninstaller: %v", err)
		return
	}
	os.Chmod(to, 0o755)
}

func sameFile(a, b string) bool {
	x, e1 := os.Stat(a)
	y, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(x, y)
}

const afterUpdate = "--after-update"

// waitForOld lets the launcher that started this one close first, because only one can be open.
func waitForOld() {
	if len(os.Args) < 3 || os.Args[1] != afterUpdate {
		return
	}
	pid, err := strconv.Atoi(os.Args[2])
	if err != nil {
		return
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return // it is gone already
	}
	gone := make(chan bool, 1)
	go func() {
		if runtime.GOOS == "windows" {
			p.Wait()
		} else {
			for p.Signal(syscall.Signal(0)) == nil {
				time.Sleep(100 * time.Millisecond)
			}
		}
		gone <- true
	}()
	select {
	case <-gone:
	case <-time.After(20 * time.Second):
		logf("the old launcher is still open")
	}
}

type seen struct {
	Version string `json:"version"`
}

// noteVersion finds out whether this launcher is new here. It is written down once the window shows, so that a start which
// only brings an open launcher forward does not count.
func (a *App) noteVersion() {
	var s seen
	readJSON(filepath.Join(homeDir(), "seen.json"), &s)
	a.isNew = s.Version != launcherVersion && a.installed() && (s.Version == "" || newer(launcherVersion, s.Version))
}

func (a *App) windowShown() {
	a.shown.Do(func() {
		writeJSON(filepath.Join(homeDir(), "seen.json"), seen{launcherVersion})
		exe, err := os.Executable()
		if err != nil {
			return
		}
		// A newer launcher that was downloaded by hand also becomes the one the shortcuts start.
		to := a.installedLauncher()
		if a.isNew && to != "" && exists(to) && !sameFile(exe, to) {
			if _, err := putLauncher(exe, to); err != nil {
				logf("installed launcher: %v", err)
			}
			bringUninstaller(a.now().root)
		}
		for _, p := range []string{exe, to} {
			if p == "" {
				continue
			}
			l, _ := os.ReadDir(filepath.Dir(p))
			for _, e := range l {
				if strings.HasPrefix(e.Name(), filepath.Base(p)) && strings.HasSuffix(e.Name(), oldLauncher) {
					os.Remove(filepath.Join(filepath.Dir(p), e.Name()))
				}
			}
		}
	})
}
