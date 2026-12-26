package main

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestUnpackTar(t *testing.T) {
	d := t.TempDir()
	mk := func(l ...tar.Header) string {
		p := filepath.Join(d, "a.tgz")
		f, _ := os.Create(p)
		g := gzip.NewWriter(f)
		w := tar.NewWriter(g)
		for _, h := range l {
			b := []byte(nil)
			if h.Typeflag == tar.TypeReg {
				b = []byte("hi")
			}
			h.Size, h.Mode = int64(len(b)), 0o755
			w.WriteHeader(&h)
			w.Write(b)
		}
		w.Close()
		g.Close()
		f.Close()
		return p
	}
	reg := func(n string) tar.Header { return tar.Header{Name: n, Typeflag: tar.TypeReg} }
	to := filepath.Join(d, "out")
	if os.PathSeparator == '/' {
		if err := unpack(mk(reg("x/bin/java"), reg("x/lib/a"), tar.Header{Name: "x/lib/b", Typeflag: tar.TypeSymlink, Linkname: "../bin/java"}, tar.Header{Name: "x/bin/c", Typeflag: tar.TypeLink, Linkname: "x/bin/java"}), to, "bin/java"); err != nil {
			t.Fatal(err)
		}
		for _, n := range []string{"bin/java", "lib/a", "lib/b", "bin/c"} {
			if b, err := os.ReadFile(filepath.Join(to, n)); err != nil || string(b) != "hi" {
				t.Error(n, err)
			}
		}
		if s, _ := os.Stat(filepath.Join(to, "bin/java")); s.Mode()&0o111 == 0 {
			t.Error("not a program any more")
		}
	}
	for _, h := range []tar.Header{
		reg("x/../../evil"),
		{Name: "x/l", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		{Name: "x/l", Typeflag: tar.TypeSymlink, Linkname: "../../y"},
		{Name: "x/l", Typeflag: tar.TypeLink, Linkname: "/etc/passwd"},
	} {
		if err := unpack(mk(reg("x/bin/java"), h), to, "bin/java"); err == nil && h.Name != "x/../../evil" {
			t.Errorf("let %s -> %s through", h.Name, h.Linkname)
		}
	}
	if exists(filepath.Join(d, "evil")) || exists(filepath.Join(filepath.Dir(d), "evil")) {
		t.Error("wrote outside")
	}
}
