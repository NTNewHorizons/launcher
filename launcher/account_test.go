package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountsIncludeOffline(t *testing.T) {
	a := &App{root: t.TempDir()}
	os.WriteFile(filepath.Join(a.root, "accounts.json"), []byte(`{"formatVersion":3,"accounts":[{"type":"Offline","active":true,"profile":{"name":"Nobody"}},{"type":"MSA","profile":{"name":"Owner"}},{"type":"Other","profile":{"name":"Ignored"}}]}`), 0o644)
	l := a.shownAccounts()
	if len(l) != 2 || l[0] != (shownAccount{"Nobody", true}) || l[1] != (shownAccount{"Owner", false}) {
		t.Fatal(l)
	}
	if p := a.player(); p.name != "Nobody" || !p.offline {
		t.Fatal(p)
	}
}

func TestAddOfflineAccount(t *testing.T) {
	a := &App{root: t.TempDir()}
	os.WriteFile(filepath.Join(a.root, "accounts.json"), []byte(`{"formatVersion":3,"keep":"me","accounts":[{"type":"MSA","active":true,"msa":{"token":"secret"},"profile":{"id":"abc","name":"Owner","skin":{"id":"","url":"","variant":""},"capes":[]}}]}`), 0o644)
	if err := a.addOfflineAccount("  Steve  "); err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	b, _ := os.ReadFile(filepath.Join(a.root, "accounts.json"))
	if err := json.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	if root["keep"] != "me" || root["formatVersion"] != float64(3) {
		t.Fatalf("top level changed: %v", root)
	}
	list := root["accounts"].([]any)
	if len(list) != 2 {
		t.Fatalf("accounts: %v", list)
	}
	msa := list[0].(map[string]any)
	if msa["msa"].(map[string]any)["token"] != "secret" {
		t.Fatalf("Microsoft account was changed: %v", msa)
	}
	off := list[1].(map[string]any)
	if off["type"] != "Offline" || off["active"] == true {
		t.Fatalf("offline account: %v", off)
	}
	profile := off["profile"].(map[string]any)
	if profile["name"] != "Steve" || profile["id"] != offlineUUID("Steve") || len(offlineUUID("Steve")) != 32 || offlineUUID("Steve")[12] != '3' {
		t.Fatalf("profile: %v", profile)
	}
	skin := profile["skin"].(map[string]any)
	if skin["id"] != "" || skin["url"] != "" || skin["variant"] != "" || len(profile["capes"].([]any)) != 0 {
		t.Fatalf("skin: %v", profile)
	}
	ygg := off["ygg"].(map[string]any)
	extra := ygg["extra"].(map[string]any)
	if ygg["token"] != "0" || extra["userName"] != "Steve" || len(extra["clientToken"].(string)) != 32 {
		t.Fatalf("ygg: %v", ygg)
	}
	if l := a.shownAccounts(); len(l) != 2 || l[1].Name != "Steve" || a.player().name != "Owner" {
		t.Fatal(l, a.player())
	}
	a.st.Settings.Account = "Steve"
	if p := a.player(); p.name != "Steve" || !p.offline {
		t.Fatal(a.player())
	}
}

func TestAddFirstOfflineAccountIsActive(t *testing.T) {
	a := &App{root: t.TempDir()}
	if err := a.addOfflineAccount("Alex"); err != nil {
		t.Fatal(err)
	}
	var root struct {
		FormatVersion int `json:"formatVersion"`
		Accounts      []struct {
			Active bool `json:"active"`
		} `json:"accounts"`
	}
	readJSON(filepath.Join(a.root, "accounts.json"), &root)
	if root.FormatVersion != 3 || len(root.Accounts) != 1 || !root.Accounts[0].Active || a.player().name != "Alex" {
		t.Fatalf("%+v, player %v", root, a.player())
	}
}

func TestOfflineAccountNamesAndDuplicates(t *testing.T) {
	a := &App{root: t.TempDir()}
	if err := a.addOfflineAccount("Steve"); err != nil {
		t.Fatal(err)
	}
	if err := a.addOfflineAccount("steve"); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("duplicate accepted: %v", err)
	}
	for _, n := range []string{"", "two words", "12345678901234567", "bad-name", "é"} {
		if err := a.addOfflineAccount(n); err == nil {
			t.Errorf("accepted bad name %q", n)
		}
	}
	if l := a.shownAccounts(); len(l) != 1 {
		t.Fatal(l)
	}
}

func TestRemoveOfflineAccount(t *testing.T) {
	a := &App{root: t.TempDir()}
	os.WriteFile(filepath.Join(a.root, "accounts.json"), []byte(`{"formatVersion":3,"accounts":[{"type":"MSA","active":true,"profile":{"name":"Owner"}}]}`), 0o644)
	if err := a.addOfflineAccount("Steve"); err != nil {
		t.Fatal(err)
	}
	if err := a.removeOfflineAccount("Owner"); err == nil {
		t.Fatal("removed a Microsoft account")
	}
	if err := a.removeOfflineAccount("steve"); err == nil {
		t.Fatal("removed a name in another letter case")
	}
	if err := a.removeOfflineAccount("Steve"); err != nil {
		t.Fatal(err)
	}
	if l := a.shownAccounts(); len(l) != 1 || l[0].Name != "Owner" {
		t.Fatal(l)
	}
	if err := a.removeOfflineAccount("Steve"); err == nil {
		t.Fatal("removed twice")
	}
}

func TestRemoveActiveOfflineAccount(t *testing.T) {
	a := &App{root: t.TempDir()}
	os.WriteFile(filepath.Join(a.root, "accounts.json"), []byte(`{"accounts":[{"type":"Offline","active":true,"profile":{"name":"steve"}},{"type":"Offline","profile":{"name":"Steve"}},{"type":"MSA","profile":{"name":"Owner"}}]}`), 0o644)
	if err := a.removeOfflineAccount("steve"); err != nil {
		t.Fatal(err)
	}
	if l := a.accountList(); len(l) != 2 || l[0] != (account{"Steve", true, false}) || l[1] != (account{"Owner", false, true}) {
		t.Fatal(l)
	}
}

// A Microsoft and an offline account can share a name. Prism starts the first one with the name it is given.
func TestSameNameAccounts(t *testing.T) {
	a := &App{root: t.TempDir()}
	os.WriteFile(filepath.Join(a.root, "accounts.json"), []byte(`{"accounts":[{"type":"Offline","active":true,"profile":{"name":"Steve"}},{"type":"MSA","profile":{"name":"Other"}},{"type":"MSA","msa":{"token":"secret"},"profile":{"name":"Steve"}}]}`), 0o644)
	a.st.Settings.Account = "Steve"
	for _, offline := range []bool{false, true, true} {
		a.st.Settings.AccountOffline = offline
		p := a.player()
		if p.name != "Steve" || p.offline != offline {
			t.Fatal(p)
		}
		if err := a.putFirst(p); err != nil {
			t.Fatal(err)
		}
		l := a.accountList()
		if len(l) != 3 || l[0].name != "Steve" || l[0].offline != offline {
			t.Fatal(l)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(a.root, "accounts.json")); !strings.Contains(string(b), "secret") {
		t.Fatal("the Microsoft account lost its token")
	}
}

func TestAccountChangesAtOnce(t *testing.T) {
	a := &App{root: t.TempDir()}
	names := []string{"A1", "A2", "A3", "A4", "A5", "A6", "A7", "A8"}
	errs := make(chan error, len(names))
	for _, n := range names {
		go func() { errs <- a.addOfflineAccount(n) }()
	}
	for range names {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if l := a.shownAccounts(); len(l) != len(names) {
		t.Fatal(l)
	}
}
