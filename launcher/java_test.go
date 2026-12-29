package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestSplitArgs(t *testing.T) {
	for s, want := range map[string][]string{
		"":                               nil,
		"  -Xss4M   -Da=b ":              {"-Xss4M", "-Da=b"},
		`-Dp="C:\My Games\x" -Dq=C:\y`:   {`-Dp=C:\My Games\x`, `-Dq=C:\y`},
		`"-Da=say \"hi\"" '-Db=it "is"'`: {`-Da=say "hi"`, `-Db=it "is"`},
		`"-Da=C:\\x\\"`:                  {`-Da=C:\x\`},
	} {
		got := splitArgs(s)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", s, got, want)
		}
		if again := splitArgs(joinArgs(got)); !slices.Equal(again, got) {
			t.Errorf("%s: joined and split it is %q", s, again)
		}
	}
}

func TestJavaArgs(t *testing.T) {
	for _, c := range []struct {
		major int
		extra string
		want  string
	}{
		{25, "", "-XX:+UseZGC -XX:+UseCompactObjectHeaders " + netArgs},
		{21, "", "-XX:+UseZGC -XX:+ZGenerational " + netArgs},
		{17, "", "-XX:+UseZGC " + netArgs},
		{25, "-XX:+UseG1GC", "-XX:+UseCompactObjectHeaders " + netArgs + " -XX:+UseG1GC"},
	} {
		if got := strings.Join(modernArgs(c.major, splitArgs(c.extra)), " "); got != c.want {
			t.Errorf("Java %d with %q: %s", c.major, c.extra, got)
		}
	}
	if got := strings.Join(oldArgs([]string{"-XX:+UseParallelGC"}), " "); strings.Contains(got, "+UseG1GC") || !strings.HasSuffix(got, "-XX:+UseParallelGC") {
		t.Error(got)
	}
	if got := strings.Join(starterArgs([]string{"-XX:+UseZGC", "-Da=b"}), " "); got != netArgs+" -Da=b" {
		t.Error(got)
	}
}

func TestReadVersion(t *testing.T) {
	const vm = "\nOpenJDK 64-Bit Server VM"
	for s, want := range map[string]int{
		`openjdk version "1.8.0_514"` + vm:                                 8,
		`openjdk version "25.0.5.1" 2026-11-17 LTS` + vm:                   25,
		`openjdk version "26-ea"` + vm:                                     26,
		"Picked up JAVA_TOOL_OPTIONS: -Da=b\njava version \"17.0.2\"" + vm: 17,
		`java version "1.8.0_51"` + "\nJava HotSpot(TM) Client VM":         0,
		"hello": 0,
	} {
		if got, err := readVersion(s); got != want || (err == nil) != (want != 0) {
			t.Errorf("%q: %d, %v", s, got, err)
		}
	}
	if _, _, err := findJava(filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Error("found a Java that is not there")
	}
}

func TestPrepareModernJava(t *testing.T) {
	a := &App{root: t.TempDir()}
	a.st.Settings = defaultSettings()
	a.st.Settings.ExtraJavaArgs = "-Xss4M -Da=b"
	for _, p := range []string{"mods/lwjgl3ify-3.1.3.jar", "config/lwjgl3ify-relauncher.json"} {
		os.MkdirAll(filepath.Dir(a.disk(p)), 0o755)
		os.WriteFile(a.disk(p), []byte(`{"garbageCollector":"G1GC","customOptions":[],"mixinDebug":true}`), 0o644) // from an older launcher
	}
	for v, first := range map[string]string{"": "-XX:+UseCompactObjectHeaders", "21": "-XX:+ZGenerational"} {
		a.st.Settings.ModernJava = v
		if err := a.prepare(); err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			JavaInstallationsCache, CustomOptions []string
			GarbageCollector                      string
			MixinDebug                            bool
		}
		readJSON(a.disk("config/lwjgl3ify-relauncher.json"), &cfg)
		if v == "" {
			v = newestModern
		}
		want := append([]string{"-XX:+UseZGC", first}, append(strings.Fields(netArgs), "-Xss4M", "-Da=b")...)
		if !reflect.DeepEqual(cfg.JavaInstallationsCache, []string{a.javaExe(v)}) || !slices.Equal(cfg.CustomOptions, want) || cfg.GarbageCollector != "Custom" || !cfg.MixinDebug {
			t.Errorf("Java %s: %+v", v, cfg)
		}
	}
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(a.game()), "instance.cfg"))
	if !strings.Contains(string(b), "\nJvmArgs=\""+netArgs+" -Da=b\"\n") {
		t.Errorf("the first Java gets\n%s", b)
	}
}

func TestOwnArgs(t *testing.T) {
	a := &App{}
	no := false
	for _, c := range []struct {
		s    Settings
		want string
	}{
		{Settings{}, "-XX:+UseZGC -XX:+UseCompactObjectHeaders " + netArgs},
		{Settings{ModernJava: "21"}, "-XX:+UseZGC -XX:+ZGenerational " + netArgs},
		{Settings{ExtraJavaArgs: "-XX:+UseG1GC -Da=b"}, "-XX:+UseCompactObjectHeaders " + netArgs},
		{Settings{ModernPath: filepath.Join(t.TempDir(), "gone")}, "-XX:+UseZGC " + netArgs},
		{Settings{Modern: &no}, "-XX:+UseG1GC " + g1Args + " " + netArgs},
	} {
		a.st.Settings = c.s
		if got := strings.Join(a.ownArgs(), " "); got != c.want {
			t.Errorf("%+v: %s", c.s, got)
		}
	}
}
