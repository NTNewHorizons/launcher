package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Recipes of Immersive Vehicles. The mod only lists them after a trip through the game with a setting switched on, so
// they are read from the vehicle packs in the mods folder instead. Only what the player changes goes into vehFile.

var vehNames = map[string]bool{"mtsconfig": true, "mtsconfigclient": true, "mtscraftingoverrides": true, "mtsexternaldamageoverrides": true}

type vehVariant struct {
	Sub   string     `json:"sub"`
	Name  string     `json:"name"`
	Extra [][]string `json:"extra"` // on top of the common part, one list per recipe
	Was   [][]string `json:"was,omitempty"`
}

type vehItem struct {
	Pack     string       `json:"pack"`
	PackName string       `json:"packName"`
	Sys      string       `json:"sys"`
	Kind     string       `json:"kind"`
	Name     string       `json:"name"`
	Common   [][]string   `json:"common"`
	Was      [][]string   `json:"was,omitempty"` // the pack's version, when the player's differs
	Variants []vehVariant `json:"variants"`
	Changed  bool         `json:"changed"`

	repair  [][]string
	in, out []string // of parts that craft by themselves
	auto    bool
	typ     string // what kind of part
	air     bool   // it flies
}

type vehPack struct {
	id    string
	needs map[string][]string // folder -> mods that switch it on
	bars  map[string][]string // folder -> mods that switch it off
	items map[string][]*vehItem
}

var vehMu sync.Mutex
var vehCache = map[string][]*vehPack{} // jar, size and time -> its packs

var zeroNum = regexp.MustCompile(`([\[,:\s]-?)0+(\d)`)

// relaxed turns the loose JSON that the mod accepts into the strict kind: comments, commas too many, numbers like 01.
func relaxed(b []byte) []byte {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if json.Valid(b) {
		return b
	}
	var o bytes.Buffer
	from := 0
	plain := func(to int) { o.Write(zeroNum.ReplaceAll(b[from:to], []byte("$1$2"))) }
	trim := func() {
		x := bytes.TrimRight(o.Bytes(), " \t\r\n")
		for len(x) > 0 && x[len(x)-1] == ',' {
			x = bytes.TrimRight(x[:len(x)-1], " \t\r\n")
		}
		o.Truncate(len(x))
	}
	for i := 0; i < len(b); {
		switch c := b[i]; {
		case c == '"':
			plain(i)
			j := i + 1
			for ; j < len(b) && b[j] != '"'; j++ {
				if b[j] == '\\' {
					j++
				}
			}
			j = min(j+1, len(b))
			for _, x := range b[i:j] { // a line break or tab inside a text
				if x < ' ' {
					x = ' '
				}
				o.WriteByte(x)
			}
			i, from = j, j
		case c == '/' && i+1 < len(b) && (b[i+1] == '/' || b[i+1] == '*'):
			plain(i)
			end, skip := "\n", 0
			if b[i+1] == '*' {
				end, skip = "*/", 2
			}
			if k := bytes.Index(b[i+2:], []byte(end)); k >= 0 {
				i += 2 + k + skip
			} else {
				i = len(b)
			}
			from = i
		case c == '}' || c == ']':
			plain(i)
			trim()
			o.WriteByte(c)
			i++
			from = i
		default:
			i++
		}
	}
	plain(len(b))
	return o.Bytes()
}

var vehKinds = map[string]string{"vehicles": "Vehicles", "parts": "Parts", "bullets": "Ammo", "decors": "Blocks and decoration", "poles": "Signs and poles", "roads": "Roads", "instruments": "Instruments", "items": "Items"}
var vehOrder = []string{"Vehicles", "Parts", "Ammo", "Instruments", "Blocks and decoration", "Signs and poles", "Roads", "Items"}

func oneName(l []vehVariant, general, sys string) string {
	if len(l) == 1 && l[0].Name != "" {
		return l[0].Name
	}
	if general != "" {
		return general
	}
	// "Red Ford Mustang" and "Blue Ford Mustang" are a Ford Mustang.
	var both []string
	for i, v := range l {
		w := strings.Fields(v.Name)
		if i == 0 {
			both = w
			continue
		}
		both = slices.DeleteFunc(slices.Clone(both), func(x string) bool { return !slices.Contains(w, x) })
	}
	if n := strings.Trim(strings.Join(both, " "), " -,("); len(n) > 2 {
		return n
	}
	return titled(sys)
}

func parseVehicle(kind, sys string, b []byte) *vehItem {
	var d struct {
		Motorized struct{ IsAircraft bool }
		Generic   struct{ Type string }
		General   struct {
			Name                               string
			Materials, RepairMaterials         []string
			MaterialLists, RepairMaterialLists [][]string
		}
		Definitions []struct {
			SubName, Name      string
			ExtraMaterials     []string
			ExtraMaterialLists [][]string
		}
		Effector *struct{ CrafterInputs, CrafterOutputs []string }
	}
	if json.Unmarshal(relaxed(b), &d) != nil {
		return nil
	}
	g := &d.General
	it := &vehItem{Variants: []vehVariant{}, Sys: sys, Kind: vehKinds[kind], Common: g.MaterialLists, repair: g.RepairMaterialLists, typ: d.Generic.Type, air: d.Motorized.IsAircraft}
	if g.Materials != nil {
		it.Common = [][]string{g.Materials}
	} else if it.Common == nil {
		it.Common = [][]string{{}}
	}
	if g.RepairMaterials != nil {
		it.repair = [][]string{g.RepairMaterials}
	}
	if d.Effector != nil && d.Effector.CrafterInputs != nil {
		it.auto, it.in, it.out = true, d.Effector.CrafterInputs, d.Effector.CrafterOutputs
	}
	single := kind == "items" || kind == "instruments" // these come in one version only
	if !single {
		for _, s := range d.Definitions {
			v := vehVariant{Sub: s.SubName, Name: s.Name, Extra: s.ExtraMaterialLists}
			if s.ExtraMaterials != nil {
				v.Extra = [][]string{s.ExtraMaterials}
			}
			if v.Name == "" {
				v.Name = g.Name
			}
			if len(v.Extra) != len(it.Common) {
				return nil // the mod itself refuses to craft these
			}
			it.Variants = append(it.Variants, v)
		}
		if d.Definitions == nil {
			it.Variants = []vehVariant{{Name: g.Name, Extra: make([][]string, len(it.Common))}}
		}
	}
	it.Name = oneName(it.Variants, g.Name, sys)
	count := map[string]int{}
	for _, v := range it.Variants {
		count[v.Name]++
	}
	for i := range it.Variants { // some packs give every colour the same name
		if v := &it.Variants[i]; count[v.Name] > 1 && v.Name != "" {
			v.Name += " (" + cmp.Or(strings.ToLower(human(strings.Trim(v.Sub, "_"))), "standard") + ")"
		}
	}
	if len(it.Variants) == 1 && it.Variants[0].Name == "" {
		it.Variants[0].Name = it.Name
	}
	for i := range it.Variants {
		if it.Variants[i].Name == "" {
			it.Variants[i].Name = titled(strings.Trim(it.Variants[i].Sub, "_"))
		}
	}
	any := false
	fix := func(l [][]string) {
		for i := range l {
			if l[i] == nil {
				l[i] = []string{}
			}
			l[i] = slices.DeleteFunc(l[i], func(x string) bool { return x == "" })
			any = any || len(l[i]) > 0
		}
	}
	fix(it.Common)
	for _, v := range it.Variants {
		fix(v.Extra)
	}
	if !any {
		return nil // no bench offers it
	}
	return it
}

func readVehPacks(jar string) []*vehPack {
	z, err := zip.OpenReader(jar)
	if err != nil {
		return nil
	}
	defer z.Close()
	read := func(f *zip.File) []byte {
		if f.UncompressedSize64 > 8<<20 {
			return nil
		}
		r, err := f.Open()
		if err != nil {
			return nil
		}
		defer r.Close()
		b, _ := io.ReadAll(io.LimitReader(r, 8<<20))
		return b
	}
	type def struct {
		PackID               string
		PackName             string
		FileStructure        int
		Activators, Blockers map[string][]string
	}
	var defs []def
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/packdefinition.json") {
			var d def
			if json.Unmarshal(relaxed(read(f)), &d) == nil && d.PackID != "" {
				defs = append(defs, d)
			}
		}
	}
	if defs == nil {
		for _, f := range z.File {
			if strings.HasSuffix(f.Name, "MTSPackLoader.class") {
				defs = append(defs, def{PackID: path.Base(path.Dir(f.Name))})
				break
			}
		}
	}
	var out []*vehPack
	for _, d := range defs {
		p := &vehPack{id: d.PackID, needs: d.Activators, bars: d.Blockers, items: map[string][]*vehItem{}}
		if d.PackName == "" {
			d.PackName = titled(d.PackID)
		}
		folders := []string{""}
		if d.Activators != nil {
			folders = nil
			for k := range d.Activators {
				folders = append(folders, k)
			}
		}
		for _, sub := range folders {
			pre := "assets/" + d.PackID + "/"
			if sub != "" {
				pre += sub + "/"
			}
			for _, f := range z.File {
				rel, ok := strings.CutPrefix(f.Name, pre)
				if !ok || !strings.HasSuffix(rel, ".json") || strings.HasSuffix(rel, "/packdefinition.json") {
					continue
				}
				if d.FileStructure == 2 { // everything of a thing in one folder
					if strings.HasSuffix(rel, "_item.json") {
						continue
					}
				} else if rel, ok = strings.CutPrefix(rel, "jsondefs/"); !ok {
					continue
				}
				kind, _, _ := strings.Cut(rel, "/")
				if vehKinds[kind] == "" {
					continue
				}
				if it := parseVehicle(kind, strings.TrimSuffix(path.Base(rel), ".json"), read(f)); it != nil {
					it.Pack, it.PackName = d.PackID, d.PackName
					p.items[sub] = append(p.items[sub], it)
				}
			}
		}
		out = append(out, p)
	}
	return out
}

// vehiclePacks reads every switched-on vehicle pack. Jars that did not change are not opened again.
func (a *App) vehiclePacks() []*vehItem {
	vehMu.Lock()
	defer vehMu.Unlock()
	var jars, keys []string
	for p, on := range a.scan() {
		if !on || !strings.HasSuffix(strings.ToLower(p), ".jar") {
			continue
		}
		if st, err := os.Stat(a.disk(p)); err == nil {
			jars, keys = append(jars, a.disk(p)), append(keys, fmt.Sprint(a.disk(p), st.Size(), st.ModTime().UnixNano()))
		}
	}
	got := make([][]*vehPack, len(jars))
	parallel(4, len(jars), func(i int) {
		if l, ok := vehCache[keys[i]]; ok {
			got[i] = l
		} else {
			got[i] = readVehPacks(jars[i])
		}
	})
	next, have := map[string][]*vehPack{}, map[string]bool{}
	var packs []*vehPack
	for i, k := range keys {
		next[k] = got[i]
		packs = append(packs, got[i]...)
	}
	vehCache = next
	if len(packs) == 0 {
		return nil
	}
	for _, p := range packs {
		have[p.id] = true
	}
	if slices.ContainsFunc(packs, func(p *vehPack) bool { return len(p.needs)+len(p.bars) > 0 }) {
		for _, m := range a.listMods() {
			for _, id := range m.IDs {
				have[id] = have[id] || m.On
			}
		}
	}
	there := func(l []string) bool { return slices.ContainsFunc(l, func(x string) bool { return have[x] }) }
	var out []*vehItem
	seen := map[string]bool{}
	for _, p := range packs {
		for sub, l := range p.items {
			if n := p.needs[sub]; len(n) > 0 && !there(n) || there(p.bars[sub]) {
				continue
			}
			for _, it := range l {
				if k := it.Pack + ":" + it.Sys; !seen[k] {
					seen[k] = true
					out = append(out, it)
				}
			}
		}
	}
	slices.SortFunc(out, func(x, y *vehItem) int {
		return cmp.Or(slices.Index(vehOrder, x.Kind)-slices.Index(vehOrder, y.Kind), strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), strings.Compare(x.Pack+x.Sys, y.Pack+y.Sys))
	})
	return out
}

type vehEntry map[string]json.RawMessage
type vehEdits map[string]map[string]vehEntry // pack -> thing -> what is different

func readVehEdits(b []byte) (vehEdits, error) {
	var f struct{ Overrides vehEdits }
	if json.Unmarshal(relaxed(b), &f) != nil {
		return nil, errors.New("The vehicle recipe file has a mistake in it. Use Edit as text, or Reset it, on the page before this one.")
	}
	if f.Overrides == nil {
		f.Overrides = vehEdits{}
	}
	return f.Overrides, nil
}

// laid puts an entry of the recipe file over an item, the way the mod does.
func (it *vehItem) laid(e vehEntry) *vehItem {
	n := *it
	n.Variants = slices.Clone(it.Variants)
	var common [][]string
	if json.Unmarshal(e["commonMaterialLists"], &common) == nil && common != nil {
		n.Common = common
	}
	var extra map[string][][]string
	json.Unmarshal(e["extraMaterialLists"], &extra)
	for i, v := range n.Variants {
		if l := extra[v.Sub]; l != nil {
			n.Variants[i].Extra = l
		}
	}
	return &n
}

func sameLists(x, y [][]string) bool {
	return slices.EqualFunc(x, y, func(p, q []string) bool { return slices.Equal(p, q) })
}

func (it *vehItem) sameRecipe(o *vehItem) bool {
	return sameLists(it.Common, o.Common) && slices.EqualFunc(it.Variants, o.Variants, func(x, y vehVariant) bool { return sameLists(x.Extra, y.Extra) })
}

type vehBook struct {
	Items []*vehItem        `json:"items"`
	Names map[string]string `json:"names"` // ingredient without its amount -> name
	Exact bool              `json:"exact"` // the game has told the launcher every item name
	Dump  bool              `json:"dump"`  // the setting that wipes the file at every start is on
}

const vehConf, vehDump = "config/mtsconfig.json", "\x1fgeneral\x1fgenerateOverrideConfigs\x1fvalue"

func (a *App) vehDumping() bool {
	b, err := os.ReadFile(a.disk(vehConf))
	return err == nil && readKeys(vehConf, b)[vehDump] == "true"
}

func (a *App) vehEdits() (mine, packs vehEdits, err error) {
	b, err := os.ReadFile(a.disk(vehFile))
	if err != nil {
		mine = vehEdits{}
	} else if mine, err = readVehEdits(b); err != nil {
		return nil, nil, err
	}
	if b, err := a.pristine(vehFile); err == nil {
		packs, _ = readVehEdits(b)
	}
	return mine, packs, nil
}

func (a *App) vehicles() (*vehBook, error) {
	mine, packs, err := a.vehEdits()
	if err != nil {
		return nil, err
	}
	r := &vehBook{Items: []*vehItem{}, Names: map[string]string{}, Exact: exists(a.disk("ntnh-names.txt")), Dump: a.vehDumping()}
	n := a.names()
	for _, raw := range a.vehiclePacks() {
		def := raw.laid(packs[raw.Pack][raw.Sys])
		it := raw.laid(mine[raw.Pack][raw.Sys])
		if it.Changed = !it.sameRecipe(def); it.Changed {
			it.Was = def.Common
			for i := range it.Variants {
				it.Variants[i].Was = def.Variants[i].Extra
			}
		}
		for _, x := range []*vehItem{it, def} {
			all := slices.Clone(x.Common)
			for _, v := range x.Variants {
				all = append(all, v.Extra...)
			}
			for _, l := range all {
				for _, s := range l {
					if i := strings.LastIndexByte(s, ':'); i > 0 {
						r.Names[s[:i]] = n.ingredient(s[:i])
					}
				}
			}
		}
		r.Items = append(r.Items, it)
	}
	return r, nil
}

var modernTags = map[string]string{"logs": "logWood", "logs_that_burn": "logWood", "planks": "plankWood", "wooden_slabs": "slabWood", "wooden_stairs": "stairWood", "saplings": "treeSapling", "leaves": "treeLeaves", "rods/wooden": "stickWood",
	"slimeballs": "slimeball", "sandstones": "sandstone", "sands": "sand", "cobblestones": "cobblestone", "stones": "stone"}
var tagKinds = [][2]string{{"ingots/", "ingot"}, {"nuggets/", "nugget"}, {"dusts/", "dust"}, {"gems/", "gem"}, {"ores/", "ore"}, {"storage_blocks/", "block"}, {"dyes/", "dye"}}

// Items newer than Minecraft 1.7.10 in the packs' recipes, and what the mod takes in their place.
var standIns = map[string]string{"minecraft:iron_nugget": "oredict:nuggetIron", "minecraft:copper_ingot": "oredict:ingotCopper", "minecraft:copper_block": "oredict:blockCopper", "minecraft:iron_trapdoor": "minecraft:heavy_weighted_pressure_plate",
	"minecraft:observer": "minecraft:daylight_detector", "minecraft:netherite_ingot": "minecraft:diamond", "minecraft:netherite_block": "minecraft:diamond_block", "minecraft:heart_of_the_sea": "minecraft:nether_star", "minecraft:amethyst_shard": "minecraft:quartz",
	"minecraft:chain": "minecraft:iron_bars", "minecraft:lantern": "minecraft:redstone_lamp", "minecraft:stonecutter": "minecraft:iron_axe", "minecraft:grindstone": "minecraft:stone_slab", "minecraft:lectern": "minecraft:bookshelf", "minecraft:smooth_stone": "minecraft:stone"}

// lookup says what an ingredient is in the list of names: "mod:item", "mod:item:kind", or "oredict:" and "tags:" for a
// group of alike items. kind is i or o, or nothing for something else.
func (b *nameBook) lookup(s string) (kind, id, meta string) {
	p := strings.SplitN(s, ":", 3)
	if len(p) < 2 {
		return "", s, ""
	}
	if p[0] == "oredict" || p[0] == "tags" {
		id := p[1]
		if x := modernTags[id]; x != "" {
			id = x
		}
		for _, k := range tagKinds {
			if x, ok := strings.CutPrefix(id, k[0]); ok {
				id = k[1]
				for _, w := range strings.Split(x, "_") {
					id += upFirst(w)
				}
			}
		}
		return "o", id, ""
	}
	if p[0] == "mts" {
		p[0] = "immersivevehicleslegacy"
	}
	id, meta = p[0]+":"+p[1], "0"
	if len(p) == 3 {
		meta = p[2]
	}
	if x := standIns[id]; x != "" && b.key["i\t"+id+"\t0"] == "" {
		return b.lookup(x)
	}
	return "i", id, meta
}

// ingredient names what a recipe asks for.
func (b *nameBook) ingredient(s string) string {
	kind, id, meta := b.lookup(s)
	switch kind {
	case "":
		return s
	case "o":
		if x, ok := strings.CutPrefix(id, "dye"); ok && x != "" {
			return "Any " + strings.ToLower(human(x)) + " dye"
		}
		if x, ok := strings.CutSuffix(id, "Wood"); ok && x != "" {
			return "Any wooden " + strings.ToLower(human(x))
		}
		return b.of("o", id, "") + " (any mod's)"
	}
	n := b.of("i", id, meta)
	if meta != "0" && n == b.key["i\t"+id+"\t0"] { // two items by one name
		n += " (kind " + meta + ")"
	}
	return n
}

// quantity says "48 x Screws" for "mts:screws:48".
func (b *nameBook) quantity(s string) string {
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return s
	}
	return s[i+1:] + " x " + b.ingredient(s[:i])
}

type vehPick struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Mod  string `json:"mod"`
}

// materialForms are what recipes are mostly made from, in the order a search shows them.
var materialForms = []string{"ingot", "plate", "powder", "dust", "gem", "crystal", "crystals", "nugget", "billet", "wire", "pipe", "shell", "bolt"}
var rawMaterials = map[string]bool{"minecraft:diamond": true, "minecraft:emerald": true, "minecraft:coal": true, "minecraft:redstone": true, "minecraft:quartz": true, "minecraft:dye:4": true}

// Not things to craft with: pictures of fluids, and what is left in a crucible.
var standInItem = regexp.MustCompile(`^(hbm:item\.(fluid_icon|scraps|demoshape|achievement_.*)|NotEnoughItems:.*)(:\d+)?$`)

// materialForm is the place in that list, or -1 for anything else.
func materialForm(p vehPick) int {
	if rawMaterials[p.ID] {
		return 0
	}
	if strings.HasPrefix(p.ID, "hbm:item.circuit:") {
		return len(materialForms)
	}
	n, _, _ := strings.Cut(strings.ToLower(p.Name), " (")
	if strings.HasPrefix(n, "block of ") {
		return len(materialForms)
	}
	w := strings.Fields(n)
	if len(w) < 2 {
		return -1
	}
	return slices.Index(materialForms, w[len(w)-1])
}

func fromHBM(id string) int {
	if strings.HasPrefix(id, "hbm:") {
		return 1
	}
	return 0
}

// findIngredient looks up what can go into a recipe by name or ID. kind is f for fluids, m for molten materials, i for
// single items, and anything else for items and groups of alike ones.
func (a *App) findIngredient(q, kind string) []vehPick {
	words := strings.Fields(strings.ToLower(q))
	out := []vehPick{}
	if len(words) == 0 {
		return out
	}
	n := a.names()
	type hit struct {
		vehPick
		group, rank, form int
	}
	var l []hit
	for k, name := range n.key {
		f := strings.Split(k, "\t")
		var h hit
		switch {
		case kind != "" && f[0] != kind || kind == "" && f[0] != "i" && f[0] != "o":
			continue
		case f[0] == "f" || f[0] == "m":
			if f[1] == "NONE" {
				continue
			}
			h.vehPick = vehPick{f[1], name, map[string]string{"f": "Fluid", "m": "Molten material"}[kind]}
		case f[0] == "i" && strings.Count(f[1], ":") == 1 && f[2] != "32767" && !strings.ContainsAny(f[1], " \""):
			mod, _, _ := strings.Cut(f[1], ":")
			h.vehPick = vehPick{f[1], name, map[bool]string{true: "HBM's Nuclear Tech Mod", false: titled(mod)}[mod == "hbm"]}
			if f[2] != "0" {
				h.ID += ":" + f[2]
				if name == n.key["i\t"+f[1]+"\t0"] {
					h.Name += " (kind " + f[2] + ")"
					h.rank = 1
				}
			}
		case f[0] == "o" && !strings.ContainsAny(f[1], ": \""):
			h.vehPick = vehPick{"oredict:" + f[1], n.ingredient("oredict:" + f[1]), "Any of the items called " + f[1]}
			h.rank = 1
		default:
			continue
		}
		low := strings.ToLower(h.Name + " " + h.ID)
		if slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(low, w) }) {
			continue
		}
		x, whole := strings.ToLower(h.Name), strings.Join(words, " ")
		switch {
		case x == whole:
		case strings.HasPrefix(x, whole):
			h.rank += 10
		case strings.Contains(x, whole):
			h.rank += 20
		default:
			h.rank += 30
		}
		h.form = materialForm(h.vehPick)
		switch {
		case kind == "f" || kind == "m":
		case standInItem.MatchString(h.ID):
			h.group = 3
		case x == whole:
		case h.form >= 0:
			h.group = 1
		default:
			h.group = 2
		}
		l = append(l, h)
	}
	sort.Slice(l, func(i, j int) bool {
		return cmp.Or(l[i].group-l[j].group, l[i].rank/10-l[j].rank/10, l[i].form-l[j].form, l[i].rank-l[j].rank, fromHBM(l[j].ID)-fromHBM(l[i].ID), len(l[i].Name)-len(l[j].Name), strings.Compare(l[i].Name+l[i].ID, l[j].Name+l[j].ID)) < 0
	})
	for _, h := range l[:min(len(l), 40)] {
		out = append(out, h.vehPick)
	}
	return out
}

var goodIngredient = regexp.MustCompile(`^[^:\s"\\]+:[^:\s"\\]+(:\d{1,5})?:[1-9]\d{0,5}$`)

// vehicleSet saves the player's recipe of one item. No common list means back to the pack's version.
func (a *App) vehicleSet(pack, sys string, common [][]string, extra map[string][][]string) error {
	return a.vehiclesSet([]vehRecipe{{pack, sys, common, extra}})
}

// vehiclePut puts one recipe into mine, without saving it.
func vehiclePut(all []*vehItem, mine, packs vehEdits, r vehRecipe) error {
	pack, sys, common, extra := r.Pack, r.Sys, r.Common, r.Extra
	i := slices.IndexFunc(all, func(x *vehItem) bool { return x.Pack == pack && x.Sys == sys })
	if i < 0 {
		return errors.New("That is not in the vehicle packs any more.")
	}
	raw := all[i]
	now := raw.laid(packs[pack][sys])
	def := *now
	if common != nil {
		known := map[string]bool{}
		note := func(l [][]string) {
			for _, x := range l {
				for _, s := range x {
					known[s] = true
				}
			}
		}
		check := func(old, l [][]string) error {
			if len(l) != len(old) {
				return errors.New("That recipe is not complete.")
			}
			for i := range l {
				if l[i] == nil {
					l[i] = []string{}
				}
				for _, s := range l[i] {
					if !known[s] && !goodIngredient.MatchString(s) {
						return fmt.Errorf("%s cannot be used in a recipe.", strconv.Quote(clip(s, 60)))
					}
				}
			}
			return nil
		}
		now = now.laid(nil)
		for _, x := range []*vehItem{raw, &def} {
			note(x.Common)
			for _, v := range x.Variants {
				note(v.Extra)
			}
		}
		if err := check(def.Common, common); err != nil {
			return err
		}
		now.Common = common
		for i, v := range now.Variants {
			if l, ok := extra[v.Sub]; ok {
				if err := check(v.Extra, l); err != nil {
					return err
				}
				now.Variants[i].Extra = l
			}
		}
		// Every version of it needs something to be made from, or no bench offers it.
		some := func(l [][]string) bool { return slices.ContainsFunc(l, func(x []string) bool { return len(x) > 0 }) }
		empty := !some(now.Common) && len(now.Variants) == 0
		for i, v := range now.Variants {
			empty = empty || !some(now.Common) && !some(v.Extra) && (some(def.Common) || some(def.Variants[i].Extra))
		}
		if empty {
			return errors.New("A recipe needs at least one ingredient. Without any, it cannot be crafted at all.")
		}
	}
	val := func(v any) json.RawMessage { return json.RawMessage(rawJSON(v, "")) }
	own, packs2 := mine[pack][sys], packs[pack][sys]
	if now.sameRecipe(&def) {
		if packs2 != nil {
			own = packs2
		} else {
			delete(own, "commonMaterialLists")
			delete(own, "extraMaterialLists")
			raw.tidy(own)
		}
	} else {
		if own == nil {
			own = vehEntry{}
		}
		delete(own, "commonMaterialLists")
		delete(own, "extraMaterialLists")
		if !sameLists(now.Common, raw.Common) || packs2["commonMaterialLists"] != nil {
			own["commonMaterialLists"] = val(now.Common)
		}
		x := map[string][][]string{}
		for i, v := range now.Variants {
			if !sameLists(v.Extra, raw.Variants[i].Extra) || !sameLists(v.Extra, def.Variants[i].Extra) {
				x[v.Sub] = v.Extra
			}
		}
		if len(x) > 0 {
			own["extraMaterialLists"] = val(x)
		}
		if raw.auto && own["autocrafterInputs"] == nil { // the mod clears these when an entry leaves them out
			own["autocrafterInputs"], own["autocrafterOutputs"] = val(raw.in), val(raw.out)
		}
	}
	if mine[pack] == nil {
		mine[pack] = map[string]vehEntry{}
	}
	mine[pack][sys] = own
	return nil
}

func (a *App) vehFinish(all []*vehItem, mine, packs vehEdits) error {
	// The mod's own export lists every recipe. Those that nobody changed go, so that they follow the pack's updates.
	for _, it := range all {
		if e := mine[it.Pack][it.Sys]; e != nil && packs[it.Pack][it.Sys] == nil && it.laid(e).sameRecipe(it) {
			delete(e, "commonMaterialLists")
			delete(e, "extraMaterialLists")
			it.tidy(e)
		}
	}
	for p, l := range mine {
		for s, e := range l {
			if len(e) == 0 {
				delete(l, s)
			}
		}
		if len(l) == 0 {
			delete(mine, p)
		}
	}
	return a.vehWrite(mine)
}

// tidy drops what an entry says no different from the pack.
func (it *vehItem) tidy(e vehEntry) {
	var r [][]string
	if json.Unmarshal(e["repairMaterialLists"], &r) != nil || r == nil || sameLists(r, it.repair) {
		delete(e, "repairMaterialLists")
	}
	var in, out []string
	json.Unmarshal(e["autocrafterInputs"], &in)
	json.Unmarshal(e["autocrafterOutputs"], &out)
	if reflect.DeepEqual(in, it.in) && reflect.DeepEqual(out, it.out) && e["repairMaterialLists"] == nil {
		delete(e, "autocrafterInputs")
		delete(e, "autocrafterOutputs")
	}
	for _, k := range []string{"returnedMaterialLists", "extraRepairMaterialLists", "extraReturnedMaterialLists"} { // the mod does not read these without the lists above
		if e["repairMaterialLists"] == nil {
			delete(e, k)
		}
	}
}

func (a *App) vehWrite(m vehEdits) error {
	b, err := os.ReadFile(a.disk(vehFile))
	if err != nil {
		if b = []byte(`{"overrides":{}}`); !os.IsNotExist(err) {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(a.disk(vehFile)), 0o755); err != nil {
			return err
		}
	}
	// Everything above the recipes, such as the mod's explanation, stays as it is.
	d := json.NewDecoder(bytes.NewReader(relaxed(b)))
	d.Token()
	var o bytes.Buffer
	o.WriteByte('{')
	put := func(k string, v []byte) {
		if o.Len() > 1 {
			o.WriteByte(',')
		}
		o.WriteString(rawJSON(k, "") + ":")
		o.Write(v)
	}
	for d.More() {
		k, err := d.Token()
		var v json.RawMessage
		if err != nil || d.Decode(&v) != nil {
			return errors.New("The vehicle recipe file has a mistake in it, so nothing was saved.")
		}
		if k != "overrides" {
			put(fmt.Sprint(k), v)
		}
	}
	put("overrides", []byte(rawJSON(m, "")))
	o.WriteByte('}')
	var nice bytes.Buffer
	if err := json.Indent(&nice, o.Bytes(), "", "  "); err != nil {
		return err
	}
	// With this on, the mod would write its own list over the player's at the next start.
	if a.vehDumping() {
		c, err := os.ReadFile(a.disk(vehConf))
		if err != nil {
			return err
		}
		c, _ = setKeys(vehConf, c, map[string]string{vehDump: "false"})
		if err := a.confSave(vehConf, c); err != nil {
			return err
		}
	}
	return a.confSave(vehFile, append(nice.Bytes(), '\n'))
}
