package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func isGzip(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [2]byte
	io.ReadFull(f, b[:])
	return b == [2]byte{0x1f, 0x8b}
}

// eachTar goes through a .tar.gz.
func eachTar(p string, do func(h *tar.Header, name string, r io.Reader) error) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	g, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return err
	}
	t := tar.NewReader(g)
	for {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err := do(h, path.Clean(strings.TrimPrefix(h.Name, "./")), t); err != nil {
			return err
		}
	}
}

var errFound = errors.New("found")

// inTar is stricter about .. than about odd letters: these names stay on Linux.
func inTar(p string) bool { return filepath.IsLocal(p) && !strings.ContainsRune(p, 0) }

// unpackTar is unpack for the .tar.gz files that Linux programs come in. Links may only point inside the folder.
func unpackTar(p, dest, anchor string) error {
	pre, ok := "", false
	err := eachTar(p, func(h *tar.Header, n string, _ io.Reader) error {
		if x, is := strings.CutSuffix(n, anchor); is && h.Typeflag != tar.TypeDir && (x == "" || strings.HasSuffix(x, "/")) {
			pre, ok = x, true
			return errFound
		}
		return nil
	})
	if err != nil && err != errFound {
		return err
	}
	if !ok {
		return fmt.Errorf("the download does not contain %s", anchor)
	}
	next := dest + ".new"
	os.RemoveAll(next)
	bad := errors.New("the download holds a file with an unsafe name")
	type link struct{ at, to string }
	var links []link // made last, so that no file can be written through one
	err = eachTar(p, func(h *tar.Header, n string, r io.Reader) error {
		n, in := strings.CutPrefix(n, pre)
		if !in || n == "" || n == "." || h.Typeflag == tar.TypeDir {
			return nil
		}
		if !inTar(n) {
			return bad
		}
		to := filepath.Join(next, n)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeReg:
			o, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(h.Mode)&0o755|0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(o, r)
			if e := o.Close(); err == nil {
				err = e
			}
			return err
		case tar.TypeSymlink:
			if path.IsAbs(h.Linkname) || !inTar(path.Join(path.Dir(n), h.Linkname)) {
				return bad
			}
			links = append(links, link{to, h.Linkname})
		case tar.TypeLink:
			x, in := strings.CutPrefix(path.Clean(strings.TrimPrefix(h.Linkname, "./")), pre)
			if !in || !inTar(x) {
				return bad
			}
			return os.Link(filepath.Join(next, x), to)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, l := range links {
		if err := os.Symlink(l.to, l.at); err != nil {
			return err
		}
	}
	os.RemoveAll(dest)
	return replaceFile(next, dest)
}
