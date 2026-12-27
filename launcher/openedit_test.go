package main

import (
	"os"
	"strings"
	"testing"
)

func TestOpenEdits(t *testing.T) {
	a := &App{root: t.TempDir()}
	const p = "config/x.cfg"
	was := "general {\n    I:one=1\n    I:two=2\n    I:three=3\n}\n"
	one := strings.Replace(was, "one=1", "one=10", 1)
	put(t, a.disk(p), one)
	if err := a.noteOpenEdit(p, []byte(was), []byte(one)); err != nil {
		t.Fatal(err)
	}
	put(t, a.disk(p), strings.Replace(was, "three=3", "three=30", 1)) // the game writes what it had, and a change of its own
	a.settleOpenEdits(false)
	if got := get(a.disk(p)); !strings.Contains(got, "one=10") || !strings.Contains(got, "three=30") {
		t.Fatal(got)
	}
	two := strings.Replace(get(a.disk(p)), "two=2", "two=20", 1)
	put(t, a.disk(p), two)
	a.noteOpenEdit(p, []byte(get(a.disk(p))), []byte(two))
	put(t, a.disk(p), was)
	a.settleOpenEdits(true)
	if got := get(a.disk(p)); !strings.Contains(got, "one=10") || !strings.Contains(got, "two=20") {
		t.Fatal(got)
	}
	if exists(a.own("open-edits")) {
		t.Error("not cleaned up")
	}
	// A new list of the player's, which the game does not know of, and one that was taken away again.
	const q = "config/notes.txt"
	put(t, a.disk(q), "b")
	a.noteOpenEdit(q, nil, []byte("b"))
	os.Remove(a.disk(q))
	a.settleOpenEdits(false)
	if get(a.disk(q)) != "b" {
		t.Error("a lost file did not come back")
	}
	a.forgetOpenEdit(q)
	os.Remove(a.disk(q))
	a.settleOpenEdits(true)
	if exists(a.disk(q)) {
		t.Error("a file that was taken away came back")
	}
}
