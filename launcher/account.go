package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type account struct {
	name    string // empty when the account has no Minecraft name
	offline bool
	active  bool
}

type accountFile struct {
	Accounts []struct {
		Active  bool   `json:"active"`
		Type    string `json:"type"`
		Profile struct {
			Name string `json:"name"`
		} `json:"profile"`
	} `json:"accounts"`
}

// accountFile reads only the names and kinds. Everything else in that file belongs to the engine and is left alone.
func (a *App) accountFile() (f accountFile) {
	if a.root != "" {
		readJSON(filepath.Join(a.root, "accounts.json"), &f)
	}
	return
}

// accountList is the Microsoft and offline accounts. Other kinds are left for the engine.
func (a *App) accountList() (l []account) {
	for _, x := range a.accountFile().Accounts {
		if x.Type != "MSA" && x.Type != "Offline" {
			continue
		}
		n := x.Profile.Name
		if !playerName.MatchString(n) {
			n = ""
		}
		l = append(l, account{n, x.Type == "Offline", x.Active})
	}
	return
}

// offlineUUID is the UUID Minecraft and Prism Launcher give an offline name: a version 3 UUID of
// "OfflinePlayer:<name>".
func offlineUUID(name string) string {
	sum := md5.Sum([]byte("OfflinePlayer:" + name))
	sum[6] = sum[6]&0x0f | 0x30
	sum[8] = sum[8]&0x3f | 0x80
	return hex.EncodeToString(sum[:])
}

func accountEntry(v any) (kind, name string, active bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	kind, _ = m["type"].(string)
	active, _ = m["active"].(bool)
	if p, ok := m["profile"].(map[string]any); ok {
		name, _ = p["name"].(string)
	}
	return
}

// accountsJSON reads the whole engine account file so changes keep everything else in it.
func (a *App) accountsJSON() (map[string]any, error) {
	if a.root == "" {
		return nil, errors.New("No install folder was chosen yet.")
	}
	p := filepath.Join(a.root, "accounts.json")
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	root := map[string]any{}
	if len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, &root); err != nil || root == nil {
			return nil, errors.New("The accounts file could not be read. Open " + eng.name + " to fix it.")
		}
	}
	if _, ok := root["formatVersion"]; !ok {
		root["formatVersion"] = 3
	}
	if v, ok := root["accounts"]; ok {
		if _, ok := v.([]any); !ok {
			return nil, errors.New("The accounts file could not be read. Open " + eng.name + " to fix it.")
		}
	} else {
		root["accounts"] = []any{}
	}
	return root, nil
}

// addOfflineAccount adds an offline account in the same form Prism Launcher writes.
func (a *App) addOfflineAccount(name string) error {
	name = strings.TrimSpace(name)
	if !playerName.MatchString(name) {
		return errors.New("A player name is 1 to 16 letters, numbers or underscores.")
	}
	a.accMu.Lock()
	defer a.accMu.Unlock()
	root, err := a.accountsJSON()
	if err != nil {
		return err
	}
	list := root["accounts"].([]any)
	for _, x := range list {
		if _, n, _ := accountEntry(x); n != "" && strings.EqualFold(n, name) {
			return fmt.Errorf("An account named %s is already added.", n)
		}
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	entry := map[string]any{
		"type": "Offline",
		"ygg": map[string]any{
			"iat":   time.Now().Unix(),
			"token": "0",
			"extra": map[string]any{"clientToken": hex.EncodeToString(b[:]), "userName": name},
		},
		"profile": map[string]any{
			"id":    offlineUUID(name),
			"name":  name,
			"skin":  map[string]any{"id": "", "url": "", "variant": ""},
			"capes": []any{},
		},
	}
	if len(list) == 0 {
		entry["active"] = true
	}
	root["accounts"] = append(list, entry)
	return writeJSON(filepath.Join(a.root, "accounts.json"), root)
}

// removeOfflineAccount matches the exact name, because "Steve" and "steve" are different offline players.
func (a *App) removeOfflineAccount(name string) error {
	a.accMu.Lock()
	defer a.accMu.Unlock()
	root, err := a.accountsJSON()
	if err != nil {
		return err
	}
	list := root["accounts"].([]any)
	kept := make([]any, 0, len(list))
	found, wasActive := false, false
	for _, x := range list {
		if kind, n, active := accountEntry(x); kind == "Offline" && n == name {
			found, wasActive = true, wasActive || active
			continue
		}
		kept = append(kept, x)
	}
	if !found {
		return errors.New("That offline account was not found.")
	}
	if wasActive {
		activateOne(kept)
	}
	root["accounts"] = kept
	return writeJSON(filepath.Join(a.root, "accounts.json"), root)
}

// activateOne makes a remaining account the default, a Microsoft one if there is any.
func activateOne(list []any) {
	for _, want := range []string{"MSA", "Offline"} {
		for _, x := range list {
			if kind, _, _ := accountEntry(x); kind == want {
				x.(map[string]any)["active"] = true
				return
			}
		}
	}
}

// putFirst moves an account ahead of others with the same name. Freesm is told only a name and takes the first match.
func (a *App) putFirst(p account) error {
	a.accMu.Lock()
	defer a.accMu.Unlock()
	root, err := a.accountsJSON()
	if err != nil {
		return err
	}
	list := root["accounts"].([]any)
	first := -1
	for i, x := range list {
		kind, n, _ := accountEntry(x)
		if n != p.name {
			continue
		}
		if first < 0 {
			first = i
		}
		if (kind == "Offline") != p.offline {
			continue
		}
		if i == first {
			return nil
		}
		list = slices.Delete(list, i, i+1)
		root["accounts"] = slices.Insert(list, first, x)
		return writeJSON(filepath.Join(a.root, "accounts.json"), root)
	}
	return nil
}

// clearLeftover ends an engine that runs unseen with no game, such as one left from a sign-in during which the
// launcher was closed. Until it ends, the launcher would take it for a game that is starting.
func (a *App) clearLeftover() {
	for i := 0; i < leftoverWait; i++ {
		if e, g := running(a.root); !e || g || engineWindow(a.root) {
			return
		}
		time.Sleep(time.Second)
	}
	logf("ended a leftover %s", eng.name)
	endEngine(a.root)
}

var playerName = regexp.MustCompile(`^\w{1,16}$`)

// shownAccount is an account as the page gets it. The kind goes along because two accounts can share a name.
type shownAccount struct {
	Name    string `json:"name"`
	Offline bool   `json:"offline"`
}

func (a *App) shownAccounts() []shownAccount {
	out := []shownAccount{}
	for _, x := range a.accountList() {
		if x.name != "" {
			out = append(out, shownAccount{x.name, x.offline})
		}
	}
	return out
}

// player is who the game starts as: the one picked here, else Freesm's own choice.
func (a *App) player() account {
	l := a.accountList()
	if p := a.st.Settings.Account; p != "" {
		i := slices.IndexFunc(l, func(x account) bool { return x.name == p && x.offline == a.st.Settings.AccountOffline })
		if i < 0 {
			i = slices.IndexFunc(l, func(x account) bool { return x.name == p })
		}
		if i >= 0 {
			return l[i]
		}
	}
	for _, x := range l {
		if x.active && x.name != "" {
			return x
		}
	}
	if len(l) == 1 {
		return l[0]
	}
	return account{}
}

var errPrismOpen = errors.New(eng.name + " is still open. Close it and try again.")

// signIn shows only Freesm's sign-in. Asked to start the game as a profile that does not exist, it runs its sign-in
// when nobody is signed in and then opens nothing else, not even its own main window. It stays running unseen after
// that, so it is ended here.
func (a *App) signIn(ctx context.Context, t *Task) (bool, error) {
	if len(a.accountList()) > 0 {
		return true, nil
	}
	if e, g := running(a.root); e {
		if g || engineWindow(a.root) {
			return false, errPrismOpen
		}
		endEngine(a.root)
	}
	args := []string{"-d", a.root, "-l", a.instance(), "-a", "ntnh-sign-in"}
	if len(a.accountFile().Accounts) > 0 { // its sign-in only comes up by itself when it has no account at all
		args = args[:2]
		t.Stage("In "+eng.name+", click the account name in the top right, then Manage Accounts, then Add Microsoft", "", 0)
	} else {
		t.Stage("Waiting for you to sign in with Microsoft, in the window that just opened"+signInHint, "", 0)
	}
	cmd := exec.Command(a.engineExe(), args...)
	cmd.Dir = filepath.Join(a.root, "engine")
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("could not open the sign-in window: %w", err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	begin, last, shown := time.Now(), time.Now(), false
wait:
	for {
		select {
		case <-done:
			break wait
		case <-ctx.Done():
			break wait
		case <-time.After(400 * time.Millisecond):
		}
		if len(a.accountList()) > 0 {
			time.Sleep(1500 * time.Millisecond) // lets it finish writing
			break
		}
		if engineOpen(a.root) {
			shown, last = true, time.Now()
		} else if shown && time.Since(last) > 4*time.Second || !shown && time.Since(begin) > 30*time.Second {
			break // closed without signing in, or it never came up
		}
	}
	cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
	a.win.restore()
	return len(a.accountList()) > 0, ctx.Err()
}

// accounts signs in the first account on its own. With one signed in, it opens Freesm, which manages them.
func (a *App) accounts(ctx context.Context, t *Task) (any, error) {
	if err := a.ensureEngine(ctx, t); err != nil {
		return nil, err
	}
	if err := a.prepare(); err != nil {
		return nil, err
	}
	if len(a.accountList()) == 0 {
		ok, err := a.signIn(ctx, t)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": ok, "name": a.player().name}, nil
	}
	cmd := exec.Command(a.engineExe(), "-d", a.root)
	cmd.Dir = filepath.Join(a.root, "engine")
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go cmd.Wait()
	return nil, nil
}
