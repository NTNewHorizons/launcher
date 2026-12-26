package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyMicrosoftAccounts(t *testing.T) {
	a := &App{root: t.TempDir()}
	os.WriteFile(filepath.Join(a.root, "accounts.json"), []byte(`{"accounts":[{"type":"Offline","active":true,"profile":{"name":"Nobody"}},{"type":"MSA","profile":{"name":"Owner"}}]}`), 0o644)
	if l := a.accountNames(); len(l) != 1 || l[0] != "Owner" || a.player() != "Owner" {
		t.Fatal(l, a.player())
	}
}
