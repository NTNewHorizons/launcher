#!/bin/sh
# Builds NTNH-Launcher-Mac.zip, with NTNH Launcher.app and Uninstall NTNH.app for Intel and Apple Macs, into this folder.
# Run it on a Mac with Go 1.27 or newer: https://go.dev/dl/
set -e
cd "$(dirname "$0")"
top=$(pwd)
tmp=$(mktemp -d)
app="$tmp/NTNH Launcher.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources" "$tmp/icon.iconset"
for arch in amd64 arm64; do
  (cd launcher && GOFLAGS=-mod=mod CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -tags release -trimpath -ldflags "-s -w" -o "$tmp/$arch" .)
  (cd launcher && GOFLAGS=-mod=mod CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "$tmp/un-$arch" ./uninstall)
done
lipo -create -output "$app/Contents/MacOS/NTNH Launcher" "$tmp/amd64" "$tmp/arm64"
for s in 16 32 128 256 512; do
  sips -z $s $s launcher/assets/art/icon.png --out "$tmp/icon.iconset/icon_${s}x${s}.png" >/dev/null
  sips -z $((s * 2)) $((s * 2)) launcher/assets/art/icon.png --out "$tmp/icon.iconset/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns -o "$app/Contents/Resources/icon.icns" "$tmp/icon.iconset"
version=$(sed -n 's/^const launcherVersion = "\(.*\)"/\1/p' launcher/state.go)
cat > "$app/Contents/Info.plist" <<P
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleName</key><string>NTNH Launcher</string>
<key>CFBundleIdentifier</key><string>io.github.ntnewhorizons.launcher</string>
<key>CFBundleExecutable</key><string>NTNH Launcher</string>
<key>CFBundleIconFile</key><string>icon</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>$version</string>
<key>CFBundleVersion</key><string>$version</string>
<key>LSMinimumSystemVersion</key><string>12.0</string>
<key>NSHighResolutionCapable</key><true/>
<key>NSDownloadsFolderUsageDescription</key><string>To add the mods you download from Modrinth and CurseForge.</string>
</dict></plist>
P
un="$tmp/Uninstall NTNH.app"
mkdir -p "$un/Contents/MacOS" "$un/Contents/Resources"
lipo -create -output "$un/Contents/MacOS/Uninstall NTNH" "$tmp/un-amd64" "$tmp/un-arm64"
cp "$app/Contents/Resources/icon.icns" "$un/Contents/Resources/"
sed -e 's|<string>NTNH Launcher</string>|<string>Uninstall NTNH</string>|' -e 's|ntnewhorizons.launcher<|ntnewhorizons.launcher.uninstall<|' "$app/Contents/Info.plist" > "$un/Contents/Info.plist"
codesign --force --sign - "$un"
codesign --force --sign - "$app" # not a paid signature, only the one that Apple's own chips insist on
rm -f "$top/NTNH-Launcher-Mac.zip"
mkdir "$tmp/zip"
mv "$app" "$un" "$tmp/zip/"
ditto -c -k "$tmp/zip" "$top/NTNH-Launcher-Mac.zip"
rm -rf "$tmp"
echo "Done: NTNH-Launcher-Mac.zip"
