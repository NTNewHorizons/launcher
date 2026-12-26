package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

type account struct {
	name   string // empty when the account has no Minecraft name
	active bool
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

// accountList is the Microsoft accounts. Any other kind can not show that its player owns the game.
func (a *App) accountList() (l []account) {
	for _, x := range a.accountFile().Accounts {
		if x.Type != "MSA" {
			continue
		}
		n := x.Profile.Name
		if !playerName.MatchString(n) {
			n = ""
		}
		l = append(l, account{n, x.Active})
	}
	return
}

// clearLeftover ends an engine that runs unseen with no game, such as one left from a sign-in during which the
// launcher was closed. Until it ends, the launcher would take it for a game that is starting.
func (a *App) clearLeftover() {
	for i := 0; i < 8; i++ {
		if e, g := running(a.root); !e || g || engineWindow(a.root) {
			return
		}
		time.Sleep(time.Second)
	}
	logf("ended a leftover %s", eng.name)
	endEngine(a.root)
}

var playerName = regexp.MustCompile(`^\w{1,16}$`)

func (a *App) accountNames() []string {
	out := []string{}
	for _, x := range a.accountList() {
		if x.name != "" {
			out = append(out, x.name)
		}
	}
	return out
}

// player is who the game starts as: the one picked here, else Prism's own choice.
func (a *App) player() string {
	l := a.accountList()
	if p := a.st.Settings.Account; p != "" && slices.ContainsFunc(l, func(x account) bool { return x.name == p }) {
		return p
	}
	for _, x := range l {
		if x.active && x.name != "" {
			return x.name
		}
	}
	if len(l) == 1 {
		return l[0].name
	}
	return ""
}

var errPrismOpen = errors.New(eng.name + " is still open. Close it and try again.")

// signIn shows only Prism's sign-in. Asked to start the game as a profile that does not exist, Prism runs its sign-in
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
		t.Stage("Waiting for you to sign in with Microsoft, in the window that just opened", "", 0)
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
		if engineWindow(a.root) {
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

// accounts signs in the first account on its own. With one signed in, it opens Prism, which manages them.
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
		return map[string]any{"ok": ok, "name": a.player()}, nil
	}
	cmd := exec.Command(a.engineExe(), "-d", a.root)
	cmd.Dir = filepath.Join(a.root, "engine")
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go cmd.Wait()
	return nil, nil
}
