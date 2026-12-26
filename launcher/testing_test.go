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
