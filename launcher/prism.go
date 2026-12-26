package main

type engineBuild struct{ version, sum string }

// eng is Freesm Launcher, the program that signs in and starts the game. It is a fork of Prism Launcher that can also
// play an offline account when no Microsoft account is signed in.
var eng = struct {
	name, exe, cfg string
	builds         []engineBuild // newest first; an older one is used when a newer one is gone from GitHub
}{
	name: "Freesm Launcher", exe: "freesmlauncher.exe", cfg: "freesmlauncher.cfg",
	builds: []engineBuild{
		{"3.1.0", "926a23eefde8e46315f603504cc9dae763e6bfd873e44844bed442518f29e24b"},
		{"3.0.0", "1fa2c908d9ea672b53065a4cff57e1bf105dd8b908948d16b8687737b34a9194"},
	},
}

// Installs from before used Prism Launcher, in the same folder.
const oldEngineExe, oldEngineCfg = "prismlauncher.exe", "prismlauncher.cfg"

func (b engineBuild) url() string {
	return "https://github.com/FreesmTeam/FreesmLauncher/releases/download/" + b.version + "/FreesmLauncher-Windows-MinGW-w64-Portable-" + b.version + ".zip"
}

const appName = "NTNH Launcher"
