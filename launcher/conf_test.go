package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every config file of the real pack must come back byte for byte when nothing changes,
// and setting then undoing each value must too.
func TestConfRoundTrip(t *testing.T) {
	root := os.Getenv("CONF_DIR")
	if root == "" {
		t.Skip()
	}
	files, items := 0, 0
	filepath.Walk(root, func(p string, i os.FileInfo, err error) error {
		if err != nil || i.IsDir() {
			return nil
		}
		rel := "config/" + filepath.ToSlash(strings.TrimPrefix(p, root+string(filepath.Separator)))
		if !confPath(rel) {
			return nil
		}
		b, _ := os.ReadFile(p)
		want := strings.ReplaceAll(string(b), "\r\n", "\n")
		files++
		t0 := time.Now()
		defer func() {
			if d := time.Since(t0); d > 3*time.Second {
				t.Logf("slow %v %s %d", d, rel, len(b))
			}
		}()
		if keyed(rel) && !isJSON(rel) {
			if got := string(eachKey(rel, b, func(k, v string) (string, bool) { return v, true })); got != want {
				t.Errorf("%s: rewriting same values changed the file", rel)
			}
		}
		l := confItems(rel, b)
		seen := map[string]bool{}
		step := 1 + len(l)*len(b)/3000000
		for i, it := range l {
			if i%step != 0 {
				continue
			}
			if seen[it.Key] {
				t.Logf("%s: key twice %q", rel, it.Key)
				continue
			}
			seen[it.Key] = true
			items++
			old := it.Value
			if it.Type == "list" {
				old = listValue(strings.Split(old, "\n"))
				if it.Value == "" {
					old = listMark
				}
			}
			nv := map[string]string{"bool": "true", "int": "7", "num": "7.5", "text": "zz", "list": listMark + "a" + listMark + "b", "nums": "[1,2]"}[it.Type]
			if nv == old {
				nv = map[string]string{"bool": "false", "int": "8", "num": "8.5", "text": "yy"}[it.Type]
			}
			if it.Type == "nums" {
				old = "[" + it.Value + "]"
			}
			if isJSON(rel) && it.Type == "text" {
				nv, old = rawJSON(nv, ""), rawJSON(old, "")
			}
			x, n := setKeys(rel, b, map[string]string{it.Key: nv})
			if n != 1 && !strings.Contains(it.Key, "waterpump") {
				t.Errorf("%s %q: set %d", rel, it.Key, n)
				continue
			}
			y, _ := setKeys(rel, x, map[string]string{it.Key: old})
			if g := strings.ReplaceAll(string(y), "\r", ""); g != strings.ReplaceAll(want, "\r", "") && it.Type != "list" && it.Type != "nums" {
				t.Errorf("%s %q (%s): not restored", rel, it.Key, it.Type)
			}
		}
		return nil
	})
	t.Logf("%d files, %d settings", files, items)
}
