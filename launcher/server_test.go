package main

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServerZip(t *testing.T) {
	a := testApp(t)
	pack := func(p, s string) { put(t, a.pristinePath(p), s); put(t, a.disk(p), s) }
	pack("config/a.cfg", "x {\n    I:n=1\n}\n")
	pack("config/b.cfg", "x {\n    I:n=1\n}\n")
	pack("config/lwjgl3ify.cfg", "window {\n    B:borderless=false\n}\n")
	pack("config/keyed.cfg", "x {\n    S:password=\n}\n")
	put(t, a.disk("config/b.cfg"), "x {\n    I:n=2\n}\n")
	put(t, a.disk("config/keyed.cfg"), "x {\n    S:password=hunter22hunter\n}\n")
	put(t, a.disk("config/defaultserverlist.cfg"), "my.home.example")
	put(t, a.disk("config/hbmRecipes/_hbmPress.json"), `{"recipes":[]}`)
	put(t, a.disk("config/hbmRecipes/hbmPress.json"), `{"recipes":[{"a":1}]}`)
	put(t, a.disk("config/c.cfg.ntnh-new"), "half")
	put(t, a.disk("saves/w/level.dat"), "x")
	to := filepath.Join(t.TempDir(), "x.zip")
	r, err := a.serverZip(to)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(to)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var got []string
	note := ""
	for _, f := range z.File {
		got = append(got, f.Name)
		if strings.HasPrefix(f.Name, "How") {
			o, _ := f.Open()
			b, _ := io.ReadAll(o)
			note = string(b)
		}
	}
	if w := "config/a.cfg config/b.cfg config/hbmRecipes/_hbmPress.json config/hbmRecipes/hbmPress.json How to use this.txt"; strings.Join(got, " ") != w {
		t.Errorf("in the zip: %q", got)
	}
	if strings.Join(r.Changed, " ") != "b.cfg hbmRecipes/hbmPress.json" || strings.Join(r.Hidden, " ") != "keyed.cfg" || r.Files != 4 {
		t.Errorf("%+v", r)
	}
	if !strings.Contains(note, "NTNH 2.16.0") || !strings.Contains(note, "  b.cfg") || strings.Contains(note, "hunter") {
		t.Error(note)
	}
}

func TestBorderless(t *testing.T) {
	a := testApp(t)
	p, o := a.disk("config/lwjgl3ify.cfg"), a.disk("options.txt")
	do := func(on bool) {
		t.Helper()
		if err := a.setBorderless(on); err != nil || a.borderless() != on {
			t.Fatal(on, err, get(p))
		}
	}
	do(true) // nothing there yet
	if exists(o) {
		t.Error("made an options.txt")
	}
	put(t, p, "core {\n    B:a=true\n}\n\n\nwindow {\n    B:centered=true\n}\n")
	put(t, o, "fov:0.5\nfullscreen:false\n")
	do(true)
	if !strings.Contains(get(p), "window {\n    B:borderless=true\n    B:centered=true\n}") || !strings.Contains(get(o), "fullscreen:true") || !strings.Contains(get(o), "fov:0.5") {
		t.Error(get(p), get(o))
	}
	do(false)
	if !strings.Contains(get(p), "B:a=true") || strings.Count(get(p), "borderless") != 1 || !strings.Contains(get(o), "fullscreen:true") {
		t.Error(get(p), get(o))
	}
	os.Remove(o)
}

func TestFindKinds(t *testing.T) {
	a := testApp(t)
	defer func() { book = nil }()
	put(t, a.disk("ntnh-names.txt"), "f\tOXYGEN\tLiquid Oxygen\nf\tNONE\tNone oxygen\nm\tSteel\tSteel\ni\thbm:item.ingot_steel\t0\tSteel Ingot\no\tingotSteel\tx\tSteel Ingot\n")
	for _, c := range [][3]string{{"liquid oxygen", "f", "OXYGEN"}, {"steel", "m", "Steel"}, {"steel ing", "i", "hbm:item.ingot_steel"}, {"ingot_steel", "f", ""}, {"copper", "m", "Copper"}} {
		got := ""
		if l := a.findIngredient(c[0], c[1]); len(l) > 0 {
			got = l[0].ID
			for _, x := range l {
				if c[1] == "i" && strings.HasPrefix(x.ID, "oredict:") || x.ID == "NONE" {
					t.Error(x)
				}
			}
		}
		if got != c[2] {
			t.Errorf("%v gives %q", c, got)
		}
	}
}
