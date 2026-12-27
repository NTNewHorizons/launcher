package main

import (
	"archive/zip"
	"os"
	"strings"
	"testing"
)

func TestPictures(t *testing.T) {
	a := &App{root: t.TempDir()}
	put(t, a.disk("ntnh-names.txt"), "v\t1\ten_US\tx\n")
	f, err := os.Create(a.disk(iconsZip))
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for n, s := range map[string]string{"0.png": "steel", "1.png": "water", "2.png": "circuit", "index.txt": "i\thbm:item.ingot_steel\t0\t0\no\tingotSteel\t0\nf\tWATER\t1\ni\timmersivevehicleslegacy:pack.circuit\t0\t2"} {
		w, _ := z.Create(n)
		w.Write([]byte(s))
	}
	z.Close()
	f.Close()
	for _, c := range [][3]string{{"i", "hbm:item.ingot_steel", "steel"}, {"i", "hbm:item.ingot_steel:7", "steel"}, {"", "oredict:ingotSteel", "steel"}, {"", "tags:ingots/steel", "steel"}, {"f", "WATER", "water"}, {"", "pack:circuit", "circuit"}, {"", "a:b", ""}, {"m", "Steel", ""}} {
		if got := string(a.icons().picture(a.names(), c[0], c[1])); got != c[2] {
			t.Errorf("%v: got %q", c, got)
		}
	}
}

func TestMaterialsFirst(t *testing.T) {
	a := &App{root: t.TempDir()}
	put(t, a.disk("ntnh-names.txt"), "v\t1\ten_US\tx\ni\thbm:item.fluid_icon\t203\tAlumina\ni\tchisel:aluminum_stairs.0\t0\tAluminum Stairs\ni\thbm:item.powder_aluminium\t0\tAluminium Powder\ni\thbm:item.ingot_aluminium\t0\tAluminium Ingot\ni\thbm:item.plate_aluminium\t0\tAluminium Plate\n")
	var got []string
	for _, p := range a.findIngredient("alum", "i") {
		got = append(got, p.Name)
	}
	rest := strings.Join(got, ", ")
	if !strings.HasPrefix(rest, "Aluminium Ingot, Aluminium Plate, ") || strings.Index(rest, "Aluminium Powder") > strings.Index(rest, "Aluminum Stairs") || strings.Index(rest, "Aluminum Stairs") > strings.Index(rest, "Alumina,") && strings.Contains(rest, "Alumina,") {
		t.Error(rest)
	}
}
