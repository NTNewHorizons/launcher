@echo off
rem Builds "NTNH Launcher.exe" and Uninstall.exe into this folder. Needs Go 1.27 or newer: https://go.dev/dl/
set GOFLAGS=-mod=mod
go build -C "%~dp0launcher" -trimpath -ldflags "-s -w -H=windowsgui" -o "..\NTNH Launcher.exe" .
if not errorlevel 1 go build -C "%~dp0launcher" -trimpath -ldflags "-s -w -H=windowsgui" -o "..\Uninstall.exe" ./uninstall
if errorlevel 1 (echo Build failed.) else (echo Done: NTNH Launcher.exe and Uninstall.exe)
pause
