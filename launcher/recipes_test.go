package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecipeRoundTrip(t *testing.T) {
	l, _ := filepath.Glob(filepath.Join(os.Getenv("REC_DIR"), "*.json"))
	if os.Getenv("REC_DIR") == "" {
		t.Skip()
	}
	n := 0
	for _, f := range l {
		b, _ := os.ReadFile(f)
		s, _, _, err := recipeSpans(b)
		if err != nil {
			t.Errorf("%s %v", f, err)
		}
		for _, x := range s {
			c := compact(b[x.from:x.to])
			if g := string(plainNums(markNums([]byte(c)))); g != c {
				t.Errorf("%s\n%s\n%s", f, c, g)
			}
			n++
		}
	}
	t.Log(n, "recipes in", len(l), "files")
}
