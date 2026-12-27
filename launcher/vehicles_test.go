package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestVehicleRecipes(t *testing.T) {
	a := &App{root: t.TempDir()}
	write := func(p, s string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(a.disk("mods"), 0o755)
	f, _ := os.Create(a.disk("mods/cars.jar"))
	z := zip.NewWriter(f)
	for p, s := range map[string]string{
		"assets/cars/packdefinition.json": `{"packID":"cars","packName":"Cars",}`,
		// as loose as real packs: a comment, commas too many, a number like 01
		"assets/cars/jsondefs/vehicles/kombi.json": "{ // a van\n\"general\":{\"materialLists\":[[\"tags:ingots/iron:4\",\"minecraft:glass:0:2\",]],},\"x\":[01,00,-02.5],\"definitions\":[{\"subName\":\"_red\",\"name\":\"Red Kombi\",\"extraMaterialLists\":[[\"tags:dyes/red:1\"]]},{\"subName\":\"_blue\",\"name\":\"Blue Kombi\",\"extraMaterialLists\":[[\"tags:dyes/blue:1\"]]}]}",
		"assets/cars/jsondefs/parts/press.json":    `{"general":{"name":"Press","materials":["minecraft:piston:3"]},"effector":{"crafterInputs":["minecraft:coal:1"],"crafterOutputs":["minecraft:diamond:1"]}}`,
		"assets/cars/jsondefs/items/note.json":     `{"general":{"name":"Note","materials":[]}}`,
	} {
		w, _ := z.Create(p)
		w.Write([]byte(s))
	}
	z.Close()
	f.Close()
	ship := `{"comment1":"keep me","overrides":{}}`
	write(a.disk(vehFile), ship)
	write(a.pristinePath(vehFile), ship)
	write(a.disk(vehConf), `{"general":{"generateOverrideConfigs":{"value":true,"comment":"x"}}}`)

	book := func() map[string]*vehItem {
		t.Helper()
		b, err := a.vehicles()
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]*vehItem{}
		for _, it := range b.Items {
			m[it.Sys] = it
		}
		return m
	}
	file := func() (o map[string]map[string]map[string]any) {
		t.Helper()
		b, _ := os.ReadFile(a.disk(vehFile))
		var x struct {
			Comment1  string
			Overrides map[string]map[string]map[string]any
		}
		if err := json.Unmarshal(b, &x); err != nil || x.Comment1 != "keep me" {
			t.Fatalf("%v\n%s", err, b)
		}
		return x.Overrides
	}
	m := book()
	if len(m) != 2 || m["kombi"].Name != "Kombi" || len(m["kombi"].Variants) != 2 || m["press"].Common[0][0] != "minecraft:piston:3" {
		t.Fatalf("%+v", m)
	}
	if n := a.names().ingredient("tags:ingots/iron"); n != "Iron Ingot (any mod's)" {
		t.Error(n)
	}

	// one version changed: only that is written, and the setting that would wipe it is off
	if err := a.vehicleSet("cars", "kombi", m["kombi"].Common, map[string][][]string{"_red": {{"minecraft:diamond:9"}}, "_blue": m["kombi"].Variants[1].Extra}); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]map[string]any{"cars": {"kombi": {"extraMaterialLists": map[string]any{"_red": []any{[]any{"minecraft:diamond:9"}}}}}}
	if got := file(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	if a.vehDumping() {
		t.Error("the setting that wipes the file is still on")
	}
	if m = book(); !m["kombi"].Changed || m["press"].Changed || m["kombi"].Variants[0].Was[0][0] != "tags:dyes/red:1" {
		t.Errorf("%+v", m["kombi"])
	}
	// a part that crafts keeps what it crafts
	if err := a.vehicleSet("cars", "press", [][]string{{"minecraft:piston:5"}}, nil); err != nil {
		t.Fatal(err)
	}
	if e := file()["cars"]["press"]; e["autocrafterInputs"] == nil || e["autocrafterOutputs"] == nil {
		t.Error(e)
	}
	// nonsense is turned away
	for _, l := range [][][]string{{{"diamond"}}, {{"a:b:0"}}, {{"a:b:1"}, {"a:b:1"}}, {{}}, {{`a:"b:1`}}} {
		if a.vehicleSet("cars", "press", l, nil) == nil {
			t.Error("accepted", l)
		}
	}
	// a pack update keeps them, and follows the pack everywhere else
	mine, _ := os.ReadFile(a.disk(vehFile))
	theirs := `{"comment1":"keep me","overrides":{"cars":{"kombi":{"commonMaterialLists":[["minecraft:stone:1"]]}}}}`
	out, _ := mergeConfig(vehFile, []byte(ship), mine, []byte(theirs))
	write(a.disk(vehFile), string(out))
	write(a.pristinePath(vehFile), theirs)
	m = book()
	if m["kombi"].Common[0][0] != "minecraft:stone:1" || m["kombi"].Variants[0].Extra[0][0] != "minecraft:diamond:9" || m["press"].Common[0][0] != "minecraft:piston:5" {
		t.Errorf("after the update: %s", out)
	}
	// a shared setup carries them too
	if c, ok := diffFile(vehFile, []byte(ship), mine); !ok {
		t.Error("nothing to share")
	} else if x, n := setKeys(vehFile, []byte(ship), c.Set); n == 0 || !strings.Contains(string(x), "minecraft:diamond:9") {
		t.Errorf("shared: %s", x)
	}
	// back to the pack's version, which is now its own override
	for _, s := range []string{"kombi", "press"} {
		if err := a.vehicleSet("cars", s, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if m = book(); m["kombi"].Changed || m["press"].Changed || m["kombi"].Common[0][0] != "minecraft:stone:1" || len(file()["cars"]) != 1 {
		t.Errorf("%v", file())
	}
	// the mod's full export: recipes that nobody changed do not get stuck
	write(a.disk(vehFile), `{"comment1":"keep me","overrides":{"cars":{"press":{"commonMaterialLists":[["minecraft:piston:3"]],"autocrafterInputs":["minecraft:coal:1"],"autocrafterOutputs":["minecraft:diamond:1"]}}}}`)
	write(a.pristinePath(vehFile), ship)
	if err := a.vehicleSet("cars", "kombi", [][]string{{"minecraft:dirt:1"}}, nil); err != nil {
		t.Fatal(err)
	}
	if e := file()["cars"]; e["press"] != nil || e["kombi"] == nil {
		t.Error(e)
	}
}
