package main

// eng is Prism Launcher (Cracked fork), the program that signs in and starts the game.
var eng = struct {
	name, exe, cfg string
	urls           []string
}{
	name: "Prism Launcher", exe: "prismlauncher.exe", cfg: "prismlauncher.cfg",
	urls: []string{prismURL("12.0.0"), prismURL("11.1.1")}, // the second is used when the first can not be downloaded
}

func prismURL(v string) string {
	return "https://github.com/Diegiwg/PrismLauncher-Cracked/releases/download/" + v + "/PrismLauncher-Windows-MinGW-w64-Portable-" + v + ".zip"
}

const appName = "NTNH Launcher"
