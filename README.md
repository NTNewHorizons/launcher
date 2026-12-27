# NTNH Launcher

[Website](https://ntnewhorizons.com) | [NTNH modpack](https://github.com/NTNewHorizons/NTNH) | [CurseForge](https://www.curseforge.com/minecraft/modpacks/ntnewhorizons) | [Trailer](https://www.youtube.com/watch?v=vRPZX2XQVxk) | [Discord](https://discord.gg/wtNVzeE5QB)

[![Watch the Nuclear Tech: New Horizons trailer](https://img.youtube.com/vi/vRPZX2XQVxk/maxresdefault.jpg)](https://www.youtube.com/watch?v=vRPZX2XQVxk)

Installs, updates and starts Nuclear Tech: New Horizons on Windows, Linux and Mac. [Freesm Launcher](https://github.com/FreesmTeam/FreesmLauncher), a fork of Prism Launcher, runs underneath for sign-in and starting the game.

![The main menu](docs/main-menu.webp)

| Updating the pack | Changing a machine's recipe |
| --- | --- |
| ![The update page, with what is new](docs/update.webp) | ![The recipe editor](docs/recipes.webp) |

## Download

Get the file for your system from the [Releases page](https://github.com/NTNewHorizons/launcher/releases):

- **Windows 10/11**: `NTNH-Launcher-Windows.zip`. Unzip it and open `NTNH Launcher.exe`. If Windows warns that it isn't signed, press More info, then Run anyway.
- **Linux (64-bit Intel/AMD)**: `NTNH_Launcher-Linux.tar.gz`. Unpack it and run `./ntnh-launcher`. It opens in your browser.
- **Mac (Intel and Apple chips)**: `NTNH_Launcher-Mac.zip`. macOS blocks it the first time, so allow it in System Settings > Privacy & Security > Open Anyway.

Sign in with a Microsoft account that owns Minecraft: Java Edition, or add an offline account. Servers in online mode only let Microsoft accounts in.

To remove it, run `Uninstall.exe` on Windows, `./uninstall` on Linux or `Uninstall NTNH.app` on a Mac. It comes with the download, and on Windows and Linux it is also in the install folder. It asks whether to keep your worlds.

## Building

Install [Go](https://go.dev/dl/) 1.27 or newer, then run `build.bat` on Windows, `sh build-linux.sh` for Linux, or `sh build-mac.sh` on a Mac.

The code is in `launcher`, its page is in `launcher/ui`, and the small helper mod is in `quickjoin`. The uninstaller is in `launcher/uninstall`. Run the tests with `go test ./...` in `launcher`.

**New launcher version:** change the number in `launcher/state.go`, `launcher/app.manifest` and `Read me.txt`, then remake the resource file with [rsrc](https://github.com/akavel/rsrc):

    rsrc -arch amd64 -manifest app.manifest -ico icon.ico -o rsrc_windows_amd64.syso

**New Freesm version:** add it with its SHA-256 at the top of the lists in `prism.go`, `os_linux.go` and `os_darwin.go`.

## Test branches

Testing mode in Settings makes a second copy of the game from a `test/<name>` or `updates/<name>` branch of the modpack. The branch needs an up-to-date `packwiz-sources.json`. To give it a name and description, add a `META.md` in its top folder:

    name: Primordium
    desc: What this branch adds. To test:
      1. this
      2. that

## Privacy

The launcher collects nothing and sends nothing to us. Accounts, worlds and settings stay on your computer. It only connects to:

- GitHub: the pack, Freesm Launcher, Java, LWJGL3ify and some mods
- Modrinth, CurseForge and CFWidget: mods and their updates
- the servers in your list, to show who is online

Freesm Launcher itself connects to Microsoft for sign-in, and to Mojang, Forge and Prism Launcher for the game files. All these sites have their own privacy policies.

## Code signing policy

Releases are not signed yet. We have applied to the SignPath Foundation's program for open source projects and are waiting for their answer.

Releases are built on GitHub from this repository by `.github/workflows/build.yml`, and each one is approved by hand before it is signed. Committers, reviewers and approvers are the members of the NTNewHorizons organization with write access here.

## Licenses

- Launcher code: MIT, in `LICENSE`
- NTNH artwork and backgrounds: Bufka2011 and the NTNH team (ignis_70494, toast3113, bocan), CC BY-NC-SA 4.0
- Jersey 15 and Barlow fonts: SIL Open Font License 1.1, in `licenses`
- Libraries in `third_party`: each has its own license file
- Downloaded while running: Freesm Launcher (GPL-3.0), Eclipse Temurin (GPL-2.0 with Classpath Exception), LWJGL3ify (see its page)
