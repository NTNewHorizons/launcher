package main

import (
	"os"
	"testing"
	"time"
)

// The real folder window opens, and closing it is not an error.
func TestFolderWindow(t *testing.T) {
	if os.Getenv("CI") != "" {
		t.Skip("needs a screen")
	}
	done := make(chan struct{})
	seen := false
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(200 * time.Millisecond):
			}
			if h, _, _ := pFindWindow.Call(0, u16("ntnh pick test")); h != 0 {
				seen = true
				pPostMessage.Call(h, 0x111, 2, 0) // Cancel
			}
		}
	}()
	p, err := pickFolder(&App{}, "ntnh pick test")
	close(done)
	if err != nil || p != "" || !seen {
		t.Errorf("%q %v, window seen: %v", p, err, seen)
	}
	if g, err := placeFor(os.Getenv("SystemRoot") + `\games`); err == nil {
		t.Errorf("let through %+v", g)
	}
	if g, err := placeFor(`\\server\share\x`); err == nil {
		t.Errorf("let through %+v", g)
	}
	if g, err := placeFor(`C:\`); err != nil || g.Path != `C:\`+appName {
		t.Errorf("%+v %v", g, err)
	}
}
