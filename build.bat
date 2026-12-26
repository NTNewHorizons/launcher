@echo off
rem Builds "NTNH Launcher.exe" into this folder. Needs Go 1.27 or newer: https://go.dev/dl/
cd /d "%~dp0launcher"
set GOFLAGS=-mod=mod
go build -trimpath -ldflags "-s -w -H=windowsgui" -o "..\NTNH Launcher.exe" .
if errorlevel 1 (echo Build failed.) else (echo Done: NTNH Launcher.exe)
pause
