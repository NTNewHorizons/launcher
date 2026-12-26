package main

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testApp(t *testing.T) *App {
	a := &App{root: t.TempDir()}
	a.st.PackVersion = "2.16.0"
	a.st.Settings = defaultSettings()
	a.tell()
	os.MkdirAll(a.disk("mods"), 0o755)
	os.MkdirAll(a.own(), 0o755)
	return a
}

func put(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func get(p string) string { b, _ := os.ReadFile(p); return string(b) }

func TestBackups(t *testing.T) {
	a, ctx, job := testApp(t), context.Background(), &Task{}
	w := func(s string) string { return a.disk("saves/New World/" + s) }
	put(t, w("level.dat"), "one")
	put(t, w("region/r.0.0.mca"), strings.Repeat("land", 5000))
	put(t, w("session.lock"), "x")
	os.MkdirAll(w("empty"), 0o755)
	first, err := a.backup(ctx, job, "New World", false)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	filepath.Walk(w(""), func(p string, i os.FileInfo, e error) error { return os.Chtimes(p, past, past) })
	if ids, _ := a.due(); len(ids) != 0 {
		t.Error("a world that did not change is due")
	}
	for i := 0; i < 5; i++ {
		if _, err := a.backup(ctx, job, "New World", true); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	for _, b := range a.backupsOf("New World") {
		if b.Auto {
			n++
		}
	}
	if n != keepAuto || !exists(a.backupDir("New World", first)) {
		t.Errorf("%d automatic backups, own one there: %v", n, exists(a.backupDir("New World", first)))
	}
	future := time.Now().Add(time.Minute)
	put(t, w("level.dat"), "two")
	put(t, w("new.dat"), "later")
	os.Chtimes(w("level.dat"), future, future)
	if _, err := a.restore(ctx, job, "New World", first, false); err != nil {
		t.Fatal(err)
	}
	if get(w("level.dat")) != "one" || exists(w("new.dat")) || !exists(w("empty")) || len(get(w("region/r.0.0.mca"))) != 20000 {
		t.Error("the world is not what was backed up")
	}
	// How it was just before must be the newest backup.
	if _, err := a.restore(ctx, job, "New World", a.backupsOf("New World")[0].File, true); err != nil {
		t.Fatal(err)
	}
	if get(a.disk("saves/New World (2)/new.dat")) != "later" || get(w("level.dat")) != "one" {
		t.Error("the state before the restore was lost")
	}
	// Cut off between the two moves of a restore: the world comes back.
	os.Rename(a.disk("saves/New World"), a.own("staging-old-world"))
	put(t, a.own("restoring"), "New World")
	a.returnWorld()
	if get(w("level.dat")) != "one" {
		t.Error("a cut off restore lost the world")
	}
	// Oldest automatic backup: making room must not remove the one that is being put back.
	l := a.backupsOf("New World")
	old := ""
	for _, b := range l {
		if b.Auto {
			old = b.File
		}
	}
	far := time.Now().Add(time.Hour)
	put(t, w("level.dat"), "three")
	os.Chtimes(w("level.dat"), far, far)
	if _, err := a.restore(ctx, job, "New World", old, false); err != nil || get(w("level.dat")) != "one" {
		t.Error("the oldest backup could not be put back:", err)
	}
	for _, id := range []string{"..", "a/b", `a\b`, ""} {
		if _, err := a.restore(ctx, job, id, first, false); err == nil {
			t.Errorf("%q was accepted", id)
		}
	}
	// A zip that tries to write elsewhere.
	p := a.backupDir("New World", "2020-01-01 00.00.00.zip")
	f, _ := os.Create(p)
	z := zip.NewWriter(f)
	x, _ := z.Create("New World/../../../evil")
	x.Write([]byte("x"))
	z.Close()
	f.Close()
	if _, err := a.restore(ctx, job, "New World", filepath.Base(p), false); err == nil {
		t.Error("a hostile backup was accepted")
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	before := len(a.backupsOf("New World"))
	if _, err := a.backup(stop, job, "New World", false); err == nil || len(a.backupsOf("New World")) != before || exists(a.backupDir("New World", "unfinished.part")) {
		t.Error("a stopped backup left something behind")
	}
}

func TestLowEnd(t *testing.T) {
	a := testApp(t)
	files := map[string]string{
		"options.txt":                  "fov:0.25\nrenderDistance:12\nfancyGraphics:true\nao:2\nclouds:true\nparticles:0\nmaxFps:164\nkey_key.attack:-100\n",
		"config/angelica-options.json": `{"quality":{"biome_blend_radius":3,"grass_quality":"DEFAULT","texture_filter_mode":"ANISOTROPIC"},"advanced":{"vsync_mode":"OFF"}}`,
		"config/shaders.properties":    "#a comment\nenableShaders=true\nshaderPack=Some.zip\n",
	}
	for p, s := range files {
		put(t, a.disk(p), s)
	}
	all := func() map[string]map[string]string {
		m := map[string]map[string]string{}
		for p := range files {
			m[p] = readSettings(p, []byte(get(a.disk(p))))
		}
		return m
	}
	before := all()
	a.st.Settings.RAM = 8192
	if err := a.setLowEnd(true); err != nil {
		t.Fatal(err)
	}
	on := all()
	if on["options.txt"]["renderDistance"] != "6" || on["options.txt"]["fov"] != "0.25" || on["options.txt"]["key_key.attack"] != "-100" ||
		on["config/angelica-options.json"]["quality/biome_blend_radius"] != "0" || on["config/shaders.properties"]["enableShaders"] != "false" ||
		on["config/shaders.properties"]["shaderPack"] != "Some.zip" || a.st.Settings.RAM > 4096 {
		t.Fatalf("not low: %v %d", on, a.st.Settings.RAM)
	}
	if err := a.setLowEnd(false); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(all(), before) || a.st.Settings.RAM != 8192 || a.st.Low != nil {
		t.Errorf("not put back: %v", all())
	}
	a.setLowEnd(true)
	put(t, a.disk("options.txt"), strings.Replace(get(a.disk("options.txt")), "renderDistance:6", "renderDistance:9", 1))
	a.st.Settings.RAM = 3584
	a.setLowEnd(false)
	if o := all()["options.txt"]; o["renderDistance"] != "9" || o["clouds"] != "true" || a.st.Settings.RAM != 3584 {
		t.Errorf("the player's own change was lost: %v", o)
	}
	if lowMemory(4096, 3072) != 2048 || lowMemory(8100, 4096) != 3072 || lowMemory(32000, 8192) != 4096 || lowMemory(16000, 2048) != 2048 {
		t.Error("memory")
	}
}

func jar(t *testing.T, p, info string, classes ...string) {
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, _ := z.Create("mcmod.info")
	w.Write([]byte(info))
	for _, c := range classes {
		z.Create(c)
	}
	z.Close()
	f.Close()
}

func TestCrashHelper(t *testing.T) {
	a := testApp(t)
	jar(t, a.disk("mods/boom.jar"), `[{"modid":"boom","name":"Boom Mod","version":"1"}]`, "com/boom/Bang.class")
	jar(t, a.disk("mods/other.jar"), `[{"modid":"other","name":"Other","version":"1"}]`, "org/other/Thing.class")
	rep := func(desc, trace, more string) string {
		return "---- Minecraft Crash Report ----\n// Oops.\n\nTime: now\nDescription: " + desc + "\n\n" + trace + "\n\nA detailed walkthrough of the error, its code path\n\n" + more
	}
	mc := "    at net.minecraft.world.World.updateEntity(World.java:2034)\n"
	for _, c := range []struct{ name, report, title, mod, text string }{
		{"stack", rep("Ticking entity", "java.lang.NullPointerException\n"+mc+"    at com.boom.Bang.tick(Bang.java:70)\n    at org.other.Thing.go(Thing.java:1)\n", "    Entity Name: Bang\n    Entity's Exact location: 17.50, 73.50, -0.50\n"), "A few mods could be behind this", "Boom Mod", "at 17.50, 73.50, -0.50"},
		{"named", rep("Ticking entity", "java.lang.NullPointerException\n    at org.other.Thing.go(Thing.java:1)\n", "    Suspected Mods: Boom: Space (boom)\n"), "It most likely has to do with Boom Mod", "Boom Mod", ""},
		{"cause", rep("x", "java.lang.RuntimeException: a\n    at org.other.Thing.go(Thing.java:1)\nCaused by: java.lang.Error\n    at com.boom.Bang.tick(Bang.java:7)\n", "    Suspected Mods: Unknown\n"), "A few mods could be behind this", "Boom Mod", ""},
		{"mixin", rep("x", "java.lang.NullPointerException\n    at net.minecraft.client.Minecraft.handler$cem000$boom$func_1(Minecraft.java:1)\n", ""), "It may have to do with Boom Mod", "Boom Mod", ""},
		{"memory", rep("x", "java.lang.OutOfMemoryError: Java heap space\n    at com.boom.Bang.tick(Bang.java:7)\n", ""), "The game ran out of memory", "", "Low-end PC mode"},
		{"nobody", rep("x", "java.lang.NullPointerException\n"+mc, ""), "No single mod stands out", "", ""},
		{"driver", "#\n# A fatal error has been detected by the Java Runtime Environment:\n#\n# Problematic frame:\n# C  [nvoglv64.dll+0x1234]\n#\n", "It broke in the graphics driver", "", "driver"},
	} {
		h := a.readCrash(c.report, false)
		got := ""
		if len(h.Mods) > 0 {
			got = h.Mods[0].Name
		}
		if h.Title != c.title || got != c.mod || !strings.Contains(strings.Join(h.Text, " "), c.text) {
			t.Errorf("%s: %q %q %q", c.name, h.Title, got, h.Text)
		}
		if len(h.Copy) > 2000 {
			t.Errorf("%s: %d characters do not fit in a message", c.name, len(h.Copy))
		}
	}
	h := a.readCrash(rep("x", "java.io.IOException: C:\\Users\\Somebody\\AppData\\a.txt /home/somebody/b\n"+mc, "    All players: [EntityPlayer['Somebody'/1]]\n"), false)
	if strings.Contains(strings.ToLower(h.Copy), "somebody") {
		t.Error("the copied text names the player: " + h.Copy)
	}
	if h := a.crashHelp(time.Time{}); h.Found || h.Title == "" {
		t.Error("found a report where none is")
	}
}
