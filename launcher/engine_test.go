package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeEngine is a server with the given engine versions on it.
func fakeEngine(t *testing.T, served ...string) (asked *[]string) {
	t.Helper()
	asked = new([]string)
	files := map[string][]byte{}
	builds := []engineBuild{}
	for _, v := range []string{"3.1.0", "3.0.0"} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create(eng.exe)
		w.Write([]byte(v))
		z.Close()
		sum := sha256.Sum256(b.Bytes())
		builds = append(builds, engineBuild{v, hex.EncodeToString(sum[:])})
		files[v] = b.Bytes()
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := filepath.Base(filepath.Dir(r.URL.Path))
		*asked = append(*asked, v)
		for _, x := range served {
			if x == v {
				w.Write(files[v])
				return
			}
			if x == v+" damaged" {
				w.Write([]byte("not the zip"))
				return
			}
		}
		http.NotFound(w, r)
	}))
	oldURL, oldBuilds := rewriteURL, eng.builds
	rewriteURL = func(u string) string { return s.URL + strings.TrimPrefix(u, "https://github.com") }
	eng.builds = builds
	t.Cleanup(func() { s.Close(); rewriteURL, eng.builds = oldURL, oldBuilds })
	return
}

func TestEnsureEngine(t *testing.T) {
	for _, c := range []struct {
		what, exe, has string // the program there before, and its version file
		served         []string
		want           string // the version after
		asked          string
		fails          bool
	}{
		{"missing", "", "", []string{"3.1.0", "3.0.0"}, "3.1.0", "3.1.0", false},
		{"old Prism", oldEngineExe, "", []string{"3.1.0"}, "3.1.0", "3.1.0", false},
		{"program is gone but its version file is not", "other.dll", "3.1.0", []string{"3.1.0"}, "3.1.0", "3.1.0", false},
		{"no version file", eng.exe, "", []string{"3.1.0"}, "3.1.0", "3.1.0", false},
		{"outdated", eng.exe, "2.3.2", []string{"3.1.0"}, "3.1.0", "3.1.0", false},
		{"current", eng.exe, "3.1.0", nil, "3.1.0", "", false},
		{"newer than wanted", eng.exe, "3.2.0", []string{"3.1.0"}, "3.1.0", "3.1.0", false},
		{"newest is gone", "", "", []string{"3.0.0"}, "3.0.0", "3.1.0 3.0.0", false},
		{"newest is gone and the older one is there", eng.exe, "3.0.0", []string{"3.0.0"}, "3.0.0", "3.1.0", false},
		{"outdated and nothing to download", eng.exe, "2.3.2", nil, "2.3.2", "3.1.0 3.0.0", false},
		{"outdated and damaged download", eng.exe, "2.3.2", []string{"3.1.0 damaged"}, "2.3.2", "3.1.0", false},
		{"missing and damaged download", "", "", []string{"3.1.0 damaged"}, "", "3.1.0", true},
		{"missing and nothing to download", "", "", nil, "", "3.1.0 3.0.0", true},
	} {
		t.Run(c.what, func(t *testing.T) {
			asked := fakeEngine(t, c.served...)
			a := &App{root: t.TempDir()}
			dir := filepath.Join(a.root, "engine")
			if c.exe != "" {
				p := filepath.Join(dir, c.exe)
				os.MkdirAll(filepath.Dir(p), 0o755) // on a Mac it is inside an app
				os.WriteFile(p, []byte(c.has), 0o644)
				if c.has != "" {
					os.WriteFile(a.engineVersionFile(), []byte(c.has), 0o644)
				}
			}
			err := a.ensureEngine(context.Background(), &Task{})
			if (err != nil) != c.fails {
				t.Fatal(err)
			}
			if v := a.engineVersion(); v != c.want {
				t.Fatalf("version %q, want %q", v, c.want)
			}
			if b, _ := os.ReadFile(a.engineExe()); string(b) != c.want {
				t.Fatalf("the program is %q, want %q", b, c.want)
			}
			if s := strings.Join(*asked, " "); s != c.asked {
				t.Fatalf("asked for %q, want %q", s, c.asked)
			}
			if c.want != "" && exists(filepath.Join(dir, oldEngineExe)) || exists(dir+".old") || exists(a.own("engine.zip")) {
				t.Fatal("something was left behind")
			}
		})
	}
}

func TestPrepareEngineSettings(t *testing.T) {
	a := &App{root: t.TempDir()}
	a.st.Settings = defaultSettings()
	os.WriteFile(filepath.Join(a.root, oldEngineCfg), []byte("[General]\nProxyType=HTTP\nLanguage=cs\n"), 0o644)
	os.MkdirAll(a.game(), 0o755)
	for range 2 { // the second time must not undo anything
		if err := a.prepare(); err != nil {
			t.Fatal(err)
		}
	}
	has := func(p string, want ...string) {
		b, _ := os.ReadFile(p)
		for _, w := range want {
			if strings.Count("\n"+string(b), "\n"+w+"\n") != 1 {
				t.Errorf("%s: no single %s in\n%s", filepath.Base(p), w, b)
			}
		}
	}
	has(filepath.Join(a.root, eng.cfg), "ProxyType=HTTP", "Language=cs", "FlameKeyShouldBeFetchedOnStartup=false")
	has(filepath.Join(filepath.Dir(a.game()), "instance.cfg"), "UseOptimizedJvmArgs=false", "GarbageCollectorPreset=None", "OverrideJavaArgs=true")
	if !exists(filepath.Join(a.root, "Prism Launcher_nomigrate.txt")) {
		t.Error("it would ask to copy Prism's data")
	}
}
