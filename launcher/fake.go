//go:build (!windows && !(linux && release) && !(darwin && release)) || faketest

package main

import (
	"os"
	"strings"
)

// Test builds can send every request to a local server. Never part of the released build.
func init() {
	testPort, testToken, testUI = os.Getenv("NTNH_PORT"), os.Getenv("NTNH_TOKEN"), os.Getenv("NTNH_UI")
	if p := os.Getenv("NTNH_FAKE"); p != "" {
		rewriteURL = func(u string) string {
			if strings.HasPrefix(u, "https://github.com/NTNewHorizons/") && !strings.Contains(u, "/releases/download/") { // no stand-in for these
				return u
			}
			return p + strings.TrimPrefix(u, "https:/")
		}
	}
}
