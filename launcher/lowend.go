package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

// Low-end PC mode turns down what costs the most. It remembers what was there, so switching it off puts that back, except
// for settings the player changed in the meantime.

type LowEnd struct {
	RAM   int                          `json:"ram"`
	SetTo int                          `json:"setTo"`
	Was   map[string]map[string]string `json:"was"` // file -> setting -> value before; missing means it was not there
}

var lowSettings = map[string]map[string]string{
	"options.txt": {
		"renderDistance": "6", "fancyGraphics": "false", "ao": "0", "clouds": "false", "particles": "2",
		"mipmapLevels": "0", "anisotropicFiltering": "1", "maxFps": "60", "fboEnable": "true",
	},
	"config/angelica-options.json": {
		"quality/biome_blend_radius": "0", "quality/biome_blend_mode": `"FAST"`, "quality/grass_quality": `"FAST"`,
		"quality/use_celeritas_smooth_lighting": "false", "quality/texture_filter_mode": `"NONE"`,
	},
	"config/shaders.properties": {"enableShaders": "false"},
}

func lowMemory(total, now int) int {
	want := 4096
	switch {
	case total > 0 && total < 5000:
		want = 2048
	case total > 0 && total < 9000:
		want = 3072
	}
	return min(now, want)
}

func readSettings(p string, b []byte) map[string]string {
	m := map[string]string{}
	switch {
	case p == "options.txt":
		return readOptions(b)
	case strings.HasSuffix(p, ".json"):
		var g map[string]map[string]json.RawMessage
		if json.Unmarshal(b, &g) == nil {
			for x, y := range g {
				for k, v := range y {
					m[x+"/"+k] = string(v)
				}
			}
		}
	default:
		eachKey(p, b, func(k, v string) (string, bool) { m[strings.TrimPrefix(k, "/")] = v; return "", false })
	}
	return m
}

func writeSettings(p string, b []byte, set map[string]string) ([]byte, error) {
	switch {
	case p == "options.txt":
		return writeOptions(b, set), nil
	case strings.HasSuffix(p, ".json"):
		var g map[string]map[string]json.RawMessage
		if err := json.Unmarshal(b, &g); err != nil {
			return nil, err
		}
		for k, v := range set {
			x, y, _ := strings.Cut(k, "/")
			if g[x] != nil {
				g[x][y] = json.RawMessage(v)
			}
		}
		return json.MarshalIndent(g, "", "  ")
	}
	return eachKey(p, b, func(k, v string) (string, bool) { n, ok := set[strings.TrimPrefix(k, "/")]; return n, ok }), nil
}

func (a *App) setLowEnd(on bool) error {
	if a.test {
		return errors.New("Turn testing mode off first.")
	}
	if gameRunning(a.root) {
		return errors.New("Close Minecraft first, because it writes its settings when it closes.")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if on == (a.st.Low != nil) {
		return nil
	}
	old := a.st.Low
	if on {
		old = &LowEnd{Was: map[string]map[string]string{}}
	}
	for p, low := range lowSettings {
		b, err := os.ReadFile(a.disk(p))
		if err != nil && p == "options.txt" && on {
			b, err = os.ReadFile(a.disk("config/defaultoptions.txt")) // the game did not run yet
		}
		if err != nil {
			continue
		}
		have, set := readSettings(p, b), map[string]string{}
		if on {
			was := map[string]string{}
			for k, v := range low {
				if x, ok := have[k]; ok && x != v {
					was[k], set[k] = x, v
				}
			}
			old.Was[p] = was
		} else {
			for k, v := range old.Was[p] {
				if have[k] == low[k] {
					set[k] = v
				}
			}
		}
		if len(set) == 0 {
			continue
		}
		out, err := writeSettings(p, b, set)
		if err != nil {
			logf("low-end mode, %s: %v", p, err)
			delete(old.Was, p)
			continue
		}
		if bytes.Equal(out, b) {
			continue
		}
		if err := a.writeGame(p, out); err != nil {
			return err
		}
	}
	if on {
		old.RAM = a.st.Settings.RAM
		old.SetTo = lowMemory(totalRAM(), old.RAM)
		a.st.Settings.RAM = old.SetTo
		a.st.Low = old
	} else {
		if a.st.Settings.RAM == old.SetTo {
			a.st.Settings.RAM = old.RAM
		}
		a.st.Low = nil
	}
	return a.save()
}

func (a *App) writeGame(p string, b []byte) error {
	t := a.disk(p) + ".tmp"
	if err := os.WriteFile(t, b, 0o644); err != nil {
		return err
	}
	return replaceFile(t, a.disk(p))
}
