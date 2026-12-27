package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// confAPI adds the calls behind the mod config page.
func confAPI(a *App, m map[string]apiFunc, idle func() error) {
	confFree := func(p string) error {
		if err := idle(); err != nil {
			return err
		}
		if !confPath(p) {
			return errors.New("That is not a config file.")
		}
		a.settleOpenEdits(!gameRunning(a.root))
		return nil
	}
	m["conf"] = func(r *http.Request, in func(any) error) (any, error) { return a.confGroups(), nil }
	m["conf/search"] = func(r *http.Request, in func(any) error) (any, error) {
		hits, more := a.confSearch(r.URL.Query().Get("q"), r.URL.Query().Get("mod"))
		return map[string]any{"hits": hits, "more": more}, nil
	}
	m["conf/mod"] = func(r *http.Request, in func(any) error) (any, error) {
		type full struct {
			*confFile
			Items []confItem `json:"items"`
		}
		for _, g := range a.confGroups() {
			if g.ID == r.URL.Query().Get("id") {
				l := []full{}
				for _, f := range g.Files {
					l = append(l, full{f, append([]confItem{}, f.items...)})
				}
				return map[string]any{"id": g.ID, "name": g.Name, "files": l}, nil
			}
		}
		return nil, errors.New("That mod has no settings any more.")
	}
	m["conf/recipes"] = func(r *http.Request, in func(any) error) (any, error) {
		return a.recipes(r.URL.Query().Get("path"))
	}
	m["conf/recipe"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Path     string
			I        int
			Was, Now json.RawMessage
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := confFree(q.Path); err != nil {
			return nil, err
		}
		if err := a.recipeSet(q.Path, q.I, q.Was, q.Now); err != nil {
			return nil, err
		}
		return a.recipes(q.Path)
	}
	m["conf/reviews"] = func(r *http.Request, in func(any) error) (any, error) { return a.reviews(), nil }
	m["conf/review"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Path, Sum, How string
			Take           map[int]bool
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := confFree(map[bool]string{true: vehFile, false: q.Path}[q.Path == vehReview]); err != nil {
			return nil, err
		}
		if gameRunning(a.root) {
			return nil, errors.New("Close Minecraft first.")
		}
		return nil, a.decide(q.Path, q.Sum, q.How, q.Take)
	}
	m["conf/vehicles"] = func(r *http.Request, in func(any) error) (any, error) { return a.vehicles() }
	m["conf/ingredient"] = func(r *http.Request, in func(any) error) (any, error) {
		return a.findIngredient(r.URL.Query().Get("q"), r.URL.Query().Get("kind")), nil
	}
	m["conf/vehicle"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Pack, Sys string
			Common    [][]string
			Extra     map[string][][]string
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := confFree(vehFile); err != nil {
			return nil, err
		}
		if err := a.vehicleSet(q.Pack, q.Sys, q.Common, q.Extra); err != nil {
			return nil, err
		}
		return a.vehicles()
	}
	m["conf/vehicles/set"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Items []vehRecipe
			Parts *bool // the crafting recipes that go with NTNHify
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := confFree(vehFile); err != nil {
			return nil, err
		}
		if err := a.vehiclesSet(q.Items); err != nil {
			return nil, err
		}
		if q.Parts != nil {
			if err := a.ntnhPartsSet(*q.Parts); err != nil {
				return nil, err
			}
		}
		return a.vehicles()
	}
	m["conf/vehicles/ntnh"] = func(r *http.Request, in func(any) error) (any, error) { return a.ntnhPlan() }
	m["conf/switch"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Path string
			On   bool
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := confFree(q.Path); err != nil {
			return nil, err
		}
		return nil, a.confSwitch(q.Path, q.On)
	}
	m["conf/file"] = func(r *http.Request, in func(any) error) (any, error) {
		p := r.URL.Query().Get("path")
		if !confPath(p) {
			return nil, errors.New("That is not a config file.")
		}
		f, b, err := a.confRead(p)
		if err != nil {
			return nil, err
		}
		items := f.items
		if items == nil {
			items = []confItem{}
		}
		return map[string]any{"path": p, "name": f.Name, "changed": f.Changed, "items": items, "text": strings.ReplaceAll(string(b), "\r\n", "\n"), "pack": exists(a.pristinePath(p))}, nil
	}
	m["conf/set"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Path, Key string
			Value     *string
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := confFree(q.Path); err != nil {
			return nil, err
		}
		return a.confSet(q.Path, q.Key, q.Value)
	}
	m["conf/text"] = func(r *http.Request, in func(any) error) (any, error) {
		var q struct {
			Path string
			Text *string
		}
		if err := in(&q); err != nil {
			return nil, err
		}
		if err := confFree(q.Path); err != nil {
			return nil, err
		}
		if q.Text == nil {
			return nil, a.confReset(q.Path)
		}
		return nil, a.confText(q.Path, *q.Text)
	}
}
