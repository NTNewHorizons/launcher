package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestReviewHBM(t *testing.T) {
	const p, ex = "config/hbmRecipes/hbmCrucible.json", "config/hbmRecipes/_hbmCrucible.json"
	list := func(r ...string) string {
		return "{\n  \"recipes\": [\n    " + strings.Join(r, ",\n    ") + "\n  ]\n}\n"
	}
	rec := func(n, in string) string { return `{"name":"` + n + `","input":[["Iron",` + in + `]],"duration":1.0}` }
	old := list(rec("steel", "16"), rec("brass", "8"), rec("gone", "1"), rec("tuned", "2"))
	mine := list(rec("steel", "4"), rec("brass", "8"), rec("gone", "1"), rec("tuned", "2"), rec("own", "7"))
	fresh := list(rec("steel", "20"), rec("brass", "8"), rec("tuned", "3"), rec("alloy", "5"))
	setup := func() (*App, func(string) string) {
		a := &App{root: t.TempDir()}
		os.MkdirAll(filepath.Dir(a.disk(p)), 0o755)
		os.WriteFile(a.disk(ex), []byte(old), 0o644)
		os.WriteFile(a.disk(p), []byte(mine), 0o644)
		if s := a.reviewSign(); s != "" { // takes note of HBM's old list
			t.Fatal("asked too early", s)
		}
		os.WriteFile(a.disk(ex), []byte(fresh), 0o644)
		return a, func(f string) string {
			b, _ := os.ReadFile(a.disk(f))
			var x struct {
				Recipes []struct {
					Name  string
					Input [][]any
				}
			}
			if err := json.Unmarshal(b, &x); err != nil {
				t.Fatalf("%v\n%s", err, b)
			}
			s := ""
			for _, r := range x.Recipes {
				n, _ := json.Marshal(r.Input[0][1])
				s += r.Name + string(n) + " "
			}
			return strings.TrimSpace(s)
		}
	}
	a, read := setup()
	if a.reviewSign() == "" {
		t.Fatal("not asked")
	}
	r := a.reviews()
	if len(r) != 1 || !r[0].HBM || len(r[0].Changes) != 4 {
		t.Fatalf("%+v", r)
	}
	kinds := ""
	for _, c := range r[0].Changes {
		kinds += c.Kind + " "
	}
	if kinds != "both gone changed new " {
		t.Error(kinds)
	}
	if err := a.decide(p, r[0].Sum, "merge", nil); err != nil {
		t.Fatal(err)
	}
	if got := read(p); got != "steel4 brass8 tuned3 alloy5 own7" {
		t.Error("merged:", got)
	}
	if b, err := a.recipes(p); err != nil || len(b.Changed) != 2 { // steel and own, not the ones that are HBM's
		t.Errorf("%v %+v", err, b)
	}
	if a.reviewSign() != "" {
		t.Error("still asking")
	}
	if l, _ := os.ReadDir(a.own("removed")); len(l) != 1 {
		t.Error("the old list was not kept")
	}

	a, read = setup()
	r = a.reviews()
	if err := a.decide(p, r[0].Sum, "pick", map[int]bool{0: true, 1: false, 2: false, 3: false}); err != nil {
		t.Fatal(err)
	}
	if got := read(p); got != "steel20 brass8 gone1 tuned2 own7" {
		t.Error("picked:", got)
	}

	a, _ = setup()
	r = a.reviews()
	if a.decide(p, "x", "mine", nil) == nil {
		t.Error("took a stale answer")
	}
	if err := a.decide(p, r[0].Sum, "mine", nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(a.disk(p)); string(b) != mine || a.reviewSign() != "" {
		t.Error("own list changed, or still asking")
	}
	// the next update is compared with this one, not with the first
	os.WriteFile(a.disk(ex), []byte(strings.Replace(fresh, `"alloy"`, `"alloy2"`, 1)), 0o644)
	if r = a.reviews(); len(r) != 1 || len(r[0].Changes) != 0 && len(r[0].Changes) > 2 {
		t.Errorf("%+v", r)
	}
	// back to HBM's: nothing is left to compare
	os.Remove(a.disk(p))
	if a.reviewSign() != "" || exists(a.basePath(p)) {
		t.Error("kept after going back")
	}
}

func TestReviewPack(t *testing.T) {
	const p = "config/a.json"
	base, mine, theirs := `{"a":1,"b":1,"c":["x"]}`, `{"a":2,"b":1,"c":["x","mine"]}`, `{"a":3,"b":5,"c":["x","new"],"d":1}`
	for how, want := range map[string]string{"merge": `{"a":2,"b":5,"c":["x","new","mine"],"d":1,"later":1}`, "mine": mine, "pick": `{"a":3,"b":5,"c":["x","mine"],"d":1,"later":1}`} {
		a := &App{root: t.TempDir()}
		os.MkdirAll(a.disk("config"), 0o755)
		a.noteReview(p, []byte(base), []byte(mine), []byte(theirs))
		os.Rename(a.own("review.new"), a.own("review"))
		out, _ := mergeConfig(p, []byte(base), []byte(mine), []byte(theirs))
		os.WriteFile(a.disk(p), []byte(strings.TrimSuffix(string(out), "}")+`,"later":1}`), 0o644) // something done since
		r := a.reviews()
		if len(r) != 1 || len(r[0].Changes) != 2 || r[0].Changes[0].Where != "A" {
			t.Fatalf("%+v", r)
		}
		if err := a.decide(p, r[0].Sum, how, map[int]bool{0: true, 1: false}); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(a.disk(p)); !sameValueJSON(b, []byte(want)) {
			t.Errorf("%s: %s", how, b)
		}
		if a.reviewSign() != "" {
			t.Error(how, "still asking")
		}
	}
}

func TestReviewVehicles(t *testing.T) {
	a := &App{root: t.TempDir()}
	os.MkdirAll(a.disk("mods"), 0o755)
	os.MkdirAll(a.disk("config"), 0o755)
	n := 0
	jar := func(car, red string) {
		t.Helper()
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for p, s := range map[string]string{
			"assets/cars/packdefinition.json":        `{"packID":"cars"}`,
			"assets/cars/jsondefs/vehicles/car.json": `{"general":{"materialLists":[[` + car + `]]},"definitions":[{"subName":"_red","name":"Red Car","extraMaterialLists":[[` + red + `]]},{"subName":"_blue","name":"Blue Car","extraMaterialLists":[["tags:dyes/blue:1"]]}]}`,
			"assets/cars/jsondefs/vehicles/bus.json": `{"general":{"name":"Bus","materialLists":[["minecraft:dirt:` + strconv.Itoa(n+1) + `"]]}}`,
		} {
			w, _ := z.Create(p)
			w.Write([]byte(s))
		}
		z.Close()
		l, _ := filepath.Glob(a.disk("mods/*.jar"))
		for _, f := range l {
			os.Remove(f)
		}
		n++
		os.WriteFile(a.disk("mods/cars"+strconv.Itoa(n)+".jar"), b.Bytes(), 0o644)
	}
	find := func(sys string) *vehItem {
		b, err := a.vehicles()
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range b.Items {
			if it.Sys == sys {
				return it
			}
		}
		t.Fatal("no", sys)
		return nil
	}
	start := func() {
		jar(`"minecraft:stone:4","minecraft:glass:2","minecraft:lever:1"`, `"tags:dyes/red:1"`)
		if err := a.vehicleSet("cars", "car", [][]string{{"minecraft:diamond:4", "minecraft:glass:2", "minecraft:lever:1"}}, nil); err != nil {
			t.Fatal(err)
		}
		if s := a.reviewSign(); s != "" {
			t.Fatal("asked too early")
		}
		jar(`"minecraft:stone:6","minecraft:glass:8","minecraft:lever:1","minecraft:hopper:1"`, `"tags:dyes/red:3"`)
		if a.reviewSign() == "" {
			t.Fatal("not asked")
		}
	}
	start()
	r := a.reviews()
	if len(r) != 1 || len(r[0].Changes) != 3 {
		t.Fatalf("%+v", r)
	}
	c := r[0].Changes
	if c[0].Where != "Car" || c[0].Kind != "both" || *c[0].Mine != "4 x Diamond" || *c[0].New != "6 x Stone" || c[1].Kind != "changed" || *c[1].New != "8 x Glass" || c[2].Kind != "new" {
		t.Errorf("%+v", c)
	}
	if err := a.decide(vehReview, r[0].Sum, "merge", nil); err != nil {
		t.Fatal(err)
	}
	it := find("car")
	if strings.Join(it.Common[0], " ") != "minecraft:diamond:4 minecraft:glass:8 minecraft:lever:1 minecraft:hopper:1" || it.Variants[0].Extra[0][0] != "tags:dyes/red:3" || a.reviewSign() != "" {
		t.Errorf("%+v", it)
	}
	a.vehicleSet("cars", "car", nil, nil)
	if a.reviewSign() != "" || exists(a.basePath(vehReview)) {
		t.Error("kept after going back")
	}
	start()
	r = a.reviews()
	if err := a.decide(vehReview, r[0].Sum, "mine", nil); err != nil {
		t.Fatal(err)
	}
	if it = find("car"); it.Common[0][1] != "minecraft:glass:2" || a.reviewSign() != "" || find("bus").Changed {
		t.Errorf("%+v", it)
	}
}
