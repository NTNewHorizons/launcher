package main

import "testing"

func TestMeta(t *testing.T) {
	for _, x := range [][3]string{
		{"name: Teeest\ndesc: This branch implements Test-like gameplay. To test\n  1. this\n  2. that\n  3. blahblahblah", "Teeest", "This branch implements Test-like gameplay. To test\n  1. this\n  2. that\n  3. blahblahblah"},
		{"```markdown\r\nname: Primordium\r\ndesc:\r\n  Like TFC.\r\n\r\n  name: not this\r\n```\r\n", "Primordium", "Like TFC.\n\n  name: not this"},
		{"Just words", "", "Just words"}, {"", "", ""}, {"desc: a\nname: B", "B", "a"},
	} {
		if n, d := parseMeta([]byte(x[0])); n != x[1] || d != x[2] {
			t.Errorf("%q -> %q %q", x[0], n, d)
		}
	}
	for _, x := range [][3]string{{`version = "2.16.0"`, "2.16.0", "2.17.0"}, {`version = "2.17.0"`, "2.16.0", "2.17.0"}, {`version = "2.16.0"`, "2.16.1", "2.17.0"}, {"", "2.16.0", "2.17.0"}, {`version = "2.17.0"`, "", "2.17.0"}} {
		if v := nextVersion([]byte(x[0]), x[1]); v != x[2] {
			t.Error(x, v)
		}
	}
}

func TestBigSource(t *testing.T) {
	const sum = "a243d9aa305603826a15e88087013533dd20c6c7cf4a2ede7c30dbd753130fae"
	stub := []byte("version https://git-lfs.github.com/spec/v1\noid sha256:" + sum + "\nsize 146343675\n")
	const p = "mods/HBM-NTM-[1.0.27_X5919_NTNH].jar"
	media := "https://media.githubusercontent.com/media/NTNewHorizons/NTNH/abc/mods/HBM-NTM-%5B1.0.27_X5919_NTNH%5D.jar"
	if s := bigSource("abc", p, stub, nil); s == nil || s.URL != media || s.SHA256 != sum {
		t.Errorf("not in the list: %+v", s)
	}
	listed := &Source{Path: p, URL: "https://github.com/x/y.jar", SHA256: sum}
	if s := bigSource("abc", p, stub, listed); s != listed {
		t.Errorf("in the list: %+v", s)
	}
	listed.SHA256 = "00"
	if s := bigSource("abc", p, stub, listed); s.URL != media || s.SHA256 != sum || listed.SHA256 != "00" {
		t.Errorf("the list is behind: %+v", s)
	}
	if bigSource("abc", p, []byte("PK"), nil) != nil {
		t.Error("made up a source")
	}
}
