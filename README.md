# NTNH Launcher
 
[Website](https://ntnewhorizons.com) | [NTNH modpack](https://github.com/NTNewHorizons/NTNH) | [CurseForge](https://www.curseforge.com/minecraft/modpacks/ntnewhorizons) | [Trailer](https://www.youtube.com/watch?v=vRPZX2XQVxk) | [Discord](https://discord.gg/wtNVzeE5QB)
 
[![Watch the Nuclear Tech: New Horizons trailer](https://img.youtube.com/vi/vRPZX2XQVxk/maxresdefault.jpg)](https://www.youtube.com/watch?v=vRPZX2XQVxk)
 
An installer and launcher for Nuclear Tech: New Horizons, for Windows, Linux and Mac. It is one Go program with its page
(HTML, CSS and JavaScript) built in, shown in a WebView2 window on Windows and in a browser window elsewhere. [Freesm Launcher](https://github.com/FreesmTeam/FreesmLauncher), a fork
of Prism Launcher, runs underneath for sign-in and starting the game.
 
## Download
 
Get `NTNH-Launcher-Windows.zip` from the [Releases page](https://github.com/NTNewHorizons/launcher/releases), take `NTNH Launcher.exe` out of it and open it. You need Windows 10 or 11.
You can sign in with a Microsoft account that owns Minecraft: Java Edition, or add an offline account in the launcher.
Servers in online mode only let Microsoft accounts in.
Windows may warn that the file is not signed: press More info, then Run anyway.
 
On Linux, get `NTNH_Launcher-Linux.tar.gz`, and on a Mac `NTNH_Launcher-Mac.zip`. See [Linux](#linux) and [Mac](#mac).
 
To remove it, delete the `NTNH Launcher` folder you installed to (this also deletes the worlds in it), its shortcuts, and
the `NTNH Launcher Data` folder in `%LOCALAPPDATA%`.
 
## Building
 
1. Install Go 1.27 or newer from https://go.dev/dl/
2. Run `build.bat` on Windows, `sh build-linux.sh` for Linux, or `sh build-mac.sh` on a Mac
 
Everything else it needs is in this folder. From another system:
 
    cd launcher
    GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H=windowsgui" -o "../NTNH Launcher.exe" .
 
`.github/workflows/build.yml` does the same on GitHub for all three: it tests and builds every push to `master` and every
pull request, and adds `NTNH-Launcher-Windows.zip`, `NTNH_Launcher-Linux.tar.gz` and `NTNH_Launcher-Mac.zip` to each release that
is published.
 
## What is where
 
| Folder | What |
|---|---|
| `launcher/ui` | the page: `app.js`, `style.css` |
| `launcher/main.go` | start, window, and the calls the page makes |
| `launcher/pack.go`, `zipremote.go` | installing and updating the pack from GitHub, undo |
| `launcher/testing.go`, `git.go` | testing mode: a second copy of the game made from the newest test branch |
| `launcher/site.go`, `site_windows.go`, `site.js` | the Modrinth and CurseForge window, and adding what is downloaded there |
| `launcher/mods.go`, `modinfo.go` | mods page, adding mods, newer versions on Modrinth and CurseForge |
| `launcher/confedit.go`, `confhbm.go`, `confnotes.go`, `confapi.go`, `recipes.go` | the mod config editor in Settings |
| `launcher/config.go` | keeping the player's config changes through a pack update |
| `launcher/share.go` | setup codes, setup files, bringing over an old install |
| `launcher/worlds.go` | worlds, servers, player counts |
| `launcher/backup.go` | world backups: making them, putting them back, and the automatic ones before the pack changes |
| `launcher/shots.go` | the screenshots in Share |
| `launcher/lowend.go` | Low-end PC mode |
| `launcher/crash.go` | the crash helper: what a crash report points at, in plain words |
| `launcher/self.go`, `assets/news.md` | the launcher updating itself, and the text of What's new |
| `launcher/engine.go`, `prism.go`, `account.go`, `modern.go` | Freesm Launcher, Java, sign-in, LWJGL3ify, starting the game |
| `launcher/assets` | artwork, backgrounds, the helper mod |
| `quickjoin` | source of the helper mod (`ntnh-quickjoin.jar`) |
| `third_party` | three unmodified open source libraries |
 
The version number is in `launcher/state.go`, `launcher/app.manifest` and `Read me.txt`. After changing the manifest or
icon, remake the resource file with https://github.com/akavel/rsrc:
`rsrc -arch amd64 -manifest app.manifest -ico icon.ico -o rsrc_windows_amd64.syso`
 
`go test .` runs the tests. Off Windows, the same code runs without a window for testing (`os_other.go`, `fake.go`).
 
## Freesm Launcher
 
`prism.go` lists the Freesm versions the launcher may download, newest first, each with its SHA-256. A download that does
not match is refused, and an older version is only used when a newer one is gone from GitHub.
 
After installing Freesm, the launcher writes its version to `engine/version.txt`. Before the game starts, it downloads Freesm
again when that is not the first version in the list, or when `freesmlauncher.exe` is missing. This also replaces the Prism
Launcher of older installs, which has no such file; accounts, settings and worlds are kept. When the download fails, the
Freesm version that is there still starts the game.
 
To move to a new version, put it at the top of each list with the SHA-256 GitHub shows for its file:
 
- `prism.go`: `FreesmLauncher-Windows-MinGW-w64-Portable-<version>.zip`
- `os_linux.go`: `FreesmLauncher-Linux-Qt6-Portable-<version>.tar.gz`
- `os_darwin.go`: `FreesmLauncher-macOS-<version>.zip`
 
## Testing mode
 
Testing mode in Settings makes a separate copy in `instances/NTNH-Testing`, where the player picks a branch: any
`test/<name>`, `updates/upcoming`, and for now every other `updates/<name>` except `updates/hotfix` (`notTests` in
`testing.go`). Each branch keeps its own worlds, and only the picked branch is followed.
 
A branch describes itself in a `META.md` in its top folder:
 
    name: Primordium
    desc: What this branch adds. To test:
      1. this
      2. that
 
`updates/upcoming` is also on the Update page, as the beta of the next release. Its number is the version in the branch's
`pack.toml` when that is newer than the latest release, and otherwise one step up from the latest release.
 
A branch needs an up-to-date `packwiz-sources.json`, or it is not listed. `mods/HBM-*.jar` is in Git LFS, so that one is
downloaded from the address listed there. Files left out of the game are in `notGame`, and match what
`dev/package-release.py` leaves out.
 
## The helper mod
 
Client-only, three classes. On modern Java it sets the window icon (`Icon.java` says why). It opens the world or server picked in the launcher once the main menu is up. It also writes
item names to `ntnh-names.txt`, which the config editor shows in recipes. It is compiled for Java 8 against Minecraft
1.7.10 with Forge 10.13.4.1614 in SRG names, then zipped together with `mcmod.info`.
 
## What it connects to
 
- `github.com`, `api.github.com`, `raw.githubusercontent.com`: the pack, its server list, test branches, LWJGL3ify, mods hosted there
- `github.com/FreesmTeam`: Freesm Launcher (fixed versions with SHA-256 checks, in `prism.go`)
- `github.com/adoptium`: Java 8 and 21 (fixed versions with SHA-256 checks, in `engine.go`)
- `api.modrinth.com`, `cdn.modrinth.com`, `api.cfwidget.com`, `edge.forgecdn.net`: mods and newer versions
- `modrinth.com`, `www.curseforge.com`: shown in the launcher's Add mods window
- the servers in the list, to show who is online
 
Freesm Launcher makes its own connections: to Microsoft for sign-in, and to Mojang, Forge and Prism Launcher for the game files.
 
There are no statistics, no tracking and no server of its own. Sign-in happens inside Freesm Launcher; the launcher reads
the account names from `accounts.json` and can add or remove offline accounts in it. The page talks to the program over
127.0.0.1 with a random address that is new on every start.
 
## Licenses
 
- NTNH's artwork and backgrounds: Bufka2011 and the NTNH team, CC BY-NC-SA 4.0 (ignis_70494, toast3113, bocan)
- Fonts Jersey 15 and Barlow: SIL Open Font License 1.1, in `licenses`
- `third_party`: each library has its own license file
- Downloaded while running, not included: Freesm Launcher (GPL-3.0, a fork of Prism Launcher), Eclipse Temurin (GPL-2.0 with Classpath Exception), LWJGL3ify (see its page)
 
The launcher's own code is under the MIT License, in `LICENSE`. That does not cover the artwork above.
 
## Privacy
 
The launcher collects nothing and sends nothing to its makers. It only contacts the sites listed under "What it connects
to", for what the player asks it to do. Those sites see the usual details of a download, such as the IP address, and have
their own privacy policies. Accounts, worlds and settings stay on the player's computer.
 
## Code signing policy
 
Releases are not signed yet. The plan is to apply to the SignPath Foundation's program for open source projects.
 
- Releases are built on GitHub from the code in this repository, by `.github/workflows/build.yml`.
- Every release is approved by hand before it is signed.
- Committers, reviewers and approvers: the members of the NTNewHorizons organization with write access to this repository.
 
## Linux
 
`build-linux.sh` makes `ntnh-launcher`, one program without libraries for 64-bit Intel and AMD computers. The code is in
`launcher/os_linux.go` and needs the build tag `release`; without it, a build outside Windows is the test version.
 
- The page opens as a window of its own in Chrome, Chromium, Brave, Edge or Vivaldi, or as a tab in another browser.
- It downloads Freesm Launcher and Java for Linux (fixed versions with SHA-256 checks, in `os_linux.go`).
- Modrinth and CurseForge open in the browser. For half an hour after that, a 1.7.10 mod that arrives in the Downloads
  folder is copied into the game.
 
## Mac
 
`build-mac.sh` makes `NTNH-Launcher-Mac.zip` on a Mac, for Intel and Apple chips. The code is in `launcher/os_darwin.go`. It works
like the Linux version, with Freesm Launcher and Java for Macs. On Apple chips, Java 8 runs through Rosetta; the launcher
says how to install it when it is missing.
 
The app is not signed with a paid Apple account. The first time, macOS refuses to open it; allow it under System Settings,
Privacy & Security, Open Anyway.
 
