package main

import "testing"

func TestSiteAddr(t *testing.T) {
	for _, x := range []struct{ u, p, addr, name string }{
		{"https://cdn.modrinth.com/data/a/versions/b/Natures%20Compass+1.jar?mr=1", `C:\d\x.jar`, "https://cdn.modrinth.com/data/a/versions/b/Natures%20Compass+1.jar?mr=1", "Natures Compass+1.jar"},
		{"https://mediafilez.forgecdn.net/files/3570/503/Chisel.jar", "", "https://mediafilez.forgecdn.net/files/3570/503/Chisel.jar", "Chisel.jar"},
		{"https://www.curseforge.com/api/v1/mods/558076/files/3570503/download", `C:\d\[1.7.10] Chisel.jar`, "https://edge.forgecdn.net/files/3570/503/%5B1.7.10%5D%20Chisel.jar", "[1.7.10] Chisel.jar"},
		{"https://evil.example/files/1/download", `C:\d\a.jar`, "", ""},
		{"http://cdn.modrinth.com/a.jar", "", "", ""},
		{"https://cdn.modrinth.com/a.exe", "", "", ""},
		{"https://www.curseforge.com/api/v1/mods/1/files/2/download", `C:\d\setup.exe`, "", ""},
	} {
		if addr, name, _ := siteAddr(x.u, x.p); addr != x.addr || name != x.name {
			t.Error(x.u, addr, name)
		}
	}
}
