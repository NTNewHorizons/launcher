package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestMergeList(t *testing.T) {
	for _, c := range [][4]string{ // base, mine, theirs, wanted
		{"a b", "a x", "a b c", "a x c"},     // changed one, pack added one
		{"a b", "a b m", "a b c", "a b c m"}, // both added
		{"a b c", "a c", "a b c d", "a c d"}, // deleted one stays deleted
		{"a b c", "a c", "a B c", "a c"},     // even when the pack changed it
		{"a b c", "a x c", "a B c", "a x c"}, // the player's version wins
		{"a b c", "a b x", "a B c", "a B x"}, // different entries: both count
		{"a b c", "a b x", "b c", "b x"},     // the pack removed one
		{"a b", "a b c", "a b c", "a b c"},   // the same idea twice is one
		{"", "m", "t", "t m"},
		{"a", "a", "z a", "z a"},
	} {
		got, ok := mergeList("", strings.Fields(c[0]), strings.Fields(c[1]), strings.Fields(c[2]), nil)
		if !ok || strings.Join(got, " ") != c[3] {
			t.Errorf("%q: got %q", c, got)
		}
	}
}

func TestMergeConfig(t *testing.T) {
	same := func(name, got, want string) {
		t.Helper()
		var x, y any
		if json.Unmarshal([]byte(got), &x) != nil || json.Unmarshal([]byte(want), &y) != nil || !reflect.DeepEqual(x, y) {
			t.Errorf("%s:\n%s\nwanted\n%s", name, got, want)
		}
	}
	m := func(p, b, mine, th string) string {
		out, _ := mergeConfig(p, []byte(b), []byte(mine), []byte(th))
		return string(out)
	}
	same("own vehicle recipes survive", m(vehFile, `{"c":"x","overrides":{}}`, `{"c":"x","overrides":{"mts":{"car":{"commonMaterialLists":[["a:b:1"]]}}}}`, `{"c":"y","overrides":{}}`),
		`{"c":"y","overrides":{"mts":{"car":{"commonMaterialLists":[["a:b:1"]]}}}}`)
	same("beside the pack's own", m(vehFile, `{"overrides":{}}`, `{"overrides":{"mts":{"car":{"l":[["a"]]},"bus":{"l":[["m"]]}}}}`, `{"overrides":{"mts":{"bus":{"l":[["t"]]},"van":{"l":[["t"]]}}}}`),
		`{"overrides":{"mts":{"car":{"l":[["a"]]},"bus":{"l":[["m"]]},"van":{"l":[["t"]]}}}}`)
	same("recipe lists", m("config/hbmRecipes/a.json", `{"recipes":[{"n":1},{"n":2}]}`, `{"recipes":[{"n":1},{"n":9}]}`, `{"recipes":[{"n":1},{"n":2},{"n":3}]}`), `{"recipes":[{"n":1},{"n":9},{"n":3}]}`)
	same("numbers stay whole", m("config/a.json", `{"c":[1,2,3]}`, `{"c":[1,9,3]}`, `{"c":[1,2,3,4]}`), `{"c":[1,9,3]}`)
	same("other files too", m("config/a.json", `{"a":{"x":1}}`, `{"a":{"x":1,"own":5}}`, `{"a":{"x":2},"new":true}`), `{"a":{"x":2,"own":5},"new":true}`)
	if out, n := mergeConfig("config/a.json", []byte(`{"a":1,"gone":2}`), []byte(`{"a":1,"gone":2}`), []byte(`{"a":1}`)); n != 0 || strings.Contains(string(out), "gone") {
		t.Errorf("a key the pack removed came back: %s", out)
	}
	base, mine, th := "g {\n    I:a=1\n    S:l <\n        x\n        y\n     >\n}\n", "g {\n    I:a=9\n    S:l <\n        x\n        y\n        mine\n     >\n}\n", "g {\n    I:a=5\n    I:new=7\n    S:l <\n        x\n        y\n        pack\n     >\n}\n"
	lists.Lock()
	lists.m = map[string]bool{"config/a.cfg\ng/S:l": true}
	lists.Unlock()
	out := strings.Join(strings.Fields(m("config/a.cfg", base, mine, th)), " ")
	if out != "g { I:a=9 I:new=7 S:l < x y pack mine > }" {
		t.Error(out)
	}
}
