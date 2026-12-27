package main

import (
	"errors"
	"os"
	"regexp"
	"strconv"
)

// LWJGL3ify can use a borderless window for full screen. Only Windows needs telling: elsewhere full screen is one already.

const lwjglConf, lwjglBorderless = "config/lwjgl3ify.cfg", "window/B:borderless"

var windowSection = regexp.MustCompile(`(?m)^window \{\r?\n`)

func (a *App) borderless() bool {
	b, err := os.ReadFile(a.disk(lwjglConf))
	return err == nil && readKeys(lwjglConf, b)[lwjglBorderless] == "true"
}

func (a *App) setBorderless(on bool) error {
	if gameRunning(a.root) {
		return errors.New("Close Minecraft first.")
	}
	v := strconv.FormatBool(on)
	b, err := os.ReadFile(a.disk(lwjglConf))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if _, ok := readKeys(lwjglConf, b)[lwjglBorderless]; ok {
		b, _ = setKeys(lwjglConf, b, map[string]string{lwjglBorderless: v})
	} else if at := windowSection.FindIndex(b); at != nil {
		b = append(append(append([]byte{}, b[:at[1]]...), "    B:borderless="+v+"\n"...), b[at[1]:]...)
	} else { // the mod fills in the rest at the next start
		b = append(b, "\nwindow {\n    B:borderless="+v+"\n}\n"...)
	}
	if err := os.MkdirAll(a.disk("config"), 0o755); err != nil {
		return err
	}
	if err := a.confWrite(lwjglConf, b); err != nil || !on {
		return err
	}
	// Without options.txt the pack's own defaults still have to come, so it is not made here.
	o, err := os.ReadFile(a.disk("options.txt"))
	if err != nil || readOptions(o)["fullscreen"] == "true" {
		return nil
	}
	return os.WriteFile(a.disk("options.txt"), writeOptions(o, KV{"fullscreen": "true"}), 0o644)
}
