package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClosedBadly(t *testing.T) {
	a := &App{root: t.TempDir()}
	a.st.PackVersion = "2.16.0"
	p := a.disk("logs/latest.log")
	os.MkdirAll(filepath.Dir(p), 0o755)
	old := "[02:45:05] [Client thread/INFO]: Stopping!\n"
	for _, c := range []struct {
		before, after string
		bad           bool
	}{{old, "[03:00:00] [main/INFO]: hello\n", true}, {old, "[03:00:00] [main/INFO]: hello\n" + old, false}, {"", old, false}} {
		os.WriteFile(p, []byte(c.before), 0o644)
		from, since := a.logEnd(), time.Now().Add(-time.Second)
		os.WriteFile(p, []byte(c.before+c.after), 0o644)
		if g := a.closedBadly(since, from); g != c.bad {
			t.Errorf("%q: %v", c.after, g)
		}
	}
}

func TestWindowIcon(t *testing.T) {
	a := &App{root: t.TempDir()}
	p := a.disk("config/itlt.cfg")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.MkdirAll(a.own(), 0o755)
	os.WriteFile(p, []byte("display {\r\n    B:loadCustomIcon=true\r\n    B:useTechnicIcon=false\r\n}\r\n"), 0o644)
	has := func(s string) bool {
		b, _ := os.ReadFile(p)
		return strings.Contains(string(b), "loadCustomIcon="+s+"\r\n") && strings.Contains(string(b), "useTechnicIcon=false")
	}
	a.windowIcon(true)
	if !has("true") {
		t.Fatal("touched without need")
	}
	a.windowIcon(false)
	a.windowIcon(false)
	if !has("false") || !a.st.IconOff {
		t.Fatal("not off")
	}
	a.windowIcon(true)
	if !has("true") || a.st.IconOff {
		t.Fatal("not back on")
	}
}
