package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// One button makes every vehicle recipe use what NTNH is made of. What a thing is decides what it is built from: steel
// for cars and most parts, aluminium for what flies, weapon steel for what shoots. Nothing asks for more than integrated
// circuits, and amounts follow what NTNH's own parts cost: a steel pipe is three plates, an ingot makes eight wires.

const (
	forCars   = "car"
	forAir    = "air"
	forWar    = "war"
	forEngine = "engine"
	forAmmo   = "ammo"
	forLights = "plain" // signs, instruments, decoration and cans
)

func (it *vehItem) made() string {
	t, s := it.typ, strings.ToLower(it.Sys+" "+it.Name)
	has := func(l ...string) bool {
		return slices.ContainsFunc(l, func(x string) bool { return strings.Contains(s, x) })
	}
	switch it.Kind {
	case "Vehicles":
		switch {
		case it.air:
			return forAir
		case has("tank", "ft17", "panzer", "armored", "apc"):
			return forWar
		}
		return forCars
	case "Ammo":
		return forAmmo
	case "Parts":
		switch {
		case has("spraycan", "smokecan"):
			return forLights
		case strings.HasPrefix(t, "engine"):
			return forEngine
		case strings.HasPrefix(t, "gun") && !strings.Contains(t, "extinguisher") && !strings.Contains(t, "flare") && !strings.Contains(t, "spotlight") && !has("water", "spotlight"), has("tread", "track", "turret"):
			return forWar
		case strings.HasPrefix(t, "propeller"), strings.Contains(t, "skid"), strings.Contains(t, "pontoon"), strings.Contains(t, "hoist"):
			return forAir
		}
		return forCars
	}
	return forLights
}

// swapTo is an ingredient, and how many of it take the place of how many of the old one.
type swapTo struct {
	id       string
	per, old int
}

func (t swapTo) amount(n int) int { return max(1, (n*t.per+t.old-1)/t.old) }

const steelPlate, steelIngot, steelPipe, steelBolt, steelBlock = "hbm:item.plate_steel", "hbm:item.ingot_steel", "hbm:item.pipe:30", "hbm:item.bolt:30", "hbm:tile.block_steel"

const ivSpring, ivSparkPlug, enginePiston = "mts:mtsofficialpack.spring", "mts:mtsofficialpack.sparkplug", "hbm:item.piston_selenium"

// realEngines has the pistons and spark plugs of engines where the pack is off. Aircraft have two plugs for each cylinder,
// in case one fails, and the small Allison turbine starts with a single one.
var realEngines = map[string][2]int{
	"mtsofficialpack:engineallison250": {0, 1}, "mtsofficialpack:enginefranklin0335": {6, 12},
	"mts40k:kcr9engine": {9, 18}, "mts40k:venlarengine": {18, 36}, "mts40k:vildentankengine": {12, 12},
}

// halfPistons is how the rules began.
var halfPistons = map[string]map[string]swapTo{"": {"mts piston": {enginePiston, 1, 2}}}

// ntnhWas has what the rules said before, to know a recipe that an older launcher made.
var ntnhWas = map[string]map[string]swapTo{
	forWar: {"mts spring": {"hbm:item.wire_fine:30", 4, 1}},
	"":     {"mts spring": {"hbm:item.part_generic:0", 1, 1}, "minecraft:piston": {"hbm:item.part_generic:0", 1, 1}, "mts sparkplug": {"hbm:item.wire_fine:7400", 1, 1}, "mts processor": {"hbm:item.circuit:14", 1, 1}},
}

// Springs and spark plugs stay, made from NTNH's materials. They come from the crafting table, which has its recipes in
// CraftTweaker's scripts, as NTNH's own changes do.
const ntnhScript = "scripts/ntnhify.zs"
const ntnhParts = `// Made by the NTNH Launcher: NTNHify IV crafting recipes. "Undo NTNHify" there takes this file away.
recipes.remove(<immersivevehicleslegacy:mtsofficialpack.spring>);
recipes.remove(<immersivevehicleslegacy:mtsofficialpack.sparkplug>);
recipes.addShapeless(<immersivevehicleslegacy:mtsofficialpack.spring>, [<ore:ingotSteel>]);
recipes.addShapeless(<immersivevehicleslegacy:mtsofficialpack.sparkplug>, [<ore:ingotSteel>, <ore:wireFineCopper>, <ore:gemQuartz>]);
`

func hasParts(all []*vehItem) bool {
	return slices.ContainsFunc(all, func(it *vehItem) bool { return it.Pack == "mtsofficialpack" })
}

// ntnhPartsSet puts the crafting recipes of those two there, or takes them away.
func (a *App) ntnhPartsSet(on bool) error {
	p := a.disk(ntnhScript)
	if !on {
		a.forgetOpenEdit(ntnhScript)
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if !hasParts(a.vehiclePacks()) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return a.confSave(ntnhScript, []byte(ntnhParts))
}

// ntnhFor lists the first match: rules for one use come before the rules for all.
var ntnhFor = map[string]map[string]swapTo{
	forAir: {
		"mts plating": {"hbm:item.plate_aluminium", 1, 1}, "iron ingot": {"hbm:item.ingot_aluminium", 1, 1}, "minecraft:iron_block": {"hbm:tile.block_aluminium", 1, 1}, "mts metaltube": {"hbm:item.pipe:1300", 1, 2},
		"mts circuit": {"hbm:item.circuit:9", 1, 1}, "minecraft:string": {"hbm:item.wire_fine:30", 1, 1}, "minecraft:glass_pane": {"hbm:tile.reinforced_glass_pane", 1, 1}, "minecraft:obsidian": {steelIngot, 1, 1},
	},
	forWar: {
		"mts plating": {"hbm:item.plate_weaponsteel", 1, 1}, "iron ingot": {"hbm:item.ingot_weaponsteel", 1, 1}, "mts circuit": {"hbm:item.circuit:9", 1, 1},
		"minecraft:glass_pane": {"hbm:tile.reinforced_glass_pane", 1, 1}, "minecraft:glass": {"hbm:tile.reinforced_glass", 1, 1},
	},
	forEngine: {
		"minecraft:obsidian": {"hbm:item.ingot_tungsten", 1, 1}, "minecraft:blaze_powder": {"hbm:item.coil_tungsten", 1, 4}, "mts circuit": {"hbm:item.circuit:9", 1, 1}, "minecraft:gold_nugget": {"hbm:item.wire_fine:7900", 1, 1},
	},
	forAmmo: {
		"mts plating": {steelPlate, 1, 1}, "iron nugget": {"hbm:item.nugget_lead", 1, 1}, "mts metaltube": {steelPlate, 2, 1}, "minecraft:tnt": {"hbm:item.ball_tnt", 4, 1}, "redstone": {}, // stays
	},
	forLights: {"mts metaltube": {steelPlate, 1, 1}, "mts circuit": {"hbm:item.circuit:8", 1, 1}, "mts plastic": {"hbm:item.ingot_polymer", 1, 1}},
	"": {
		"mts plating": {steelPlate, 1, 1}, "mts metaltube": {steelPipe, 1, 2}, "mts copperwire": {"hbm:item.wire_fine:2900", 1, 1}, "mts screws": {steelBolt, 1, 1}, "iron ingot": {steelIngot, 1, 1},
		"minecraft:iron_block": {steelBlock, 1, 1}, "minecraft:iron_bars": {steelPipe, 1, 4}, "minecraft:iron_trapdoor": {"hbm:item.part_generic:1", 1, 1}, "minecraft:piston": {ivSpring, 1, 1},
		"minecraft:redstone_block": {"hbm:item.motor", 1, 1}, "redstone": {"hbm:item.circuit:0", 1, 4}, "minecraft:tripwire_hook": {steelBolt, 2, 1},
		"mts hydraulics": {"hbm:item.part_generic:1", 2, 1}, "mts piston": {enginePiston, 1, 1},
		"mts circuit": {"hbm:item.circuit:8", 1, 1}, "mts processor": {"hbm:item.circuit:9", 1, 1}, "mts irsensor": {"hbm:item.circuit:9", 1, 1}, "mts headlight": {"hbm:tile.spotlight_incandescent", 1, 1},
		"mts plastic": {"hbm:item.ingot_rubber", 1, 1}, "mts explosives": {"hbm:item.ball_tnt", 1, 1}, "mts fuzeimpact": {"hbm:item.safety_fuse", 1, 1}, "mts fuzeproxy": {"hbm:item.circuit:0", 1, 1},
		"mts solidfuel": {"hbm:item.rocket_fuel", 1, 1}, "mts smallarmscartridge": {"hbm:item.casing:0", 1, 4}, "mts basecartridge": {"hbm:item.casing:1", 1, 1},
	},
}

// plainIngredient gives the same word to the different spellings of one thing.
func (b *nameBook) plainIngredient(s string) string {
	if x, ok := strings.CutPrefix(s, "mts:mtsofficialpack."); ok {
		x, _, _ = strings.Cut(x, ":")
		return "mts " + x
	}
	if s == "minecraft:iron_trapdoor" { // does not exist in this Minecraft
		return s
	}
	kind, id, meta := b.lookup(s)
	switch {
	case kind == "o" && id == "ingotIron", id == "minecraft:iron_ingot":
		return "iron ingot"
	case kind == "o" && id == "nuggetIron":
		return "iron nugget"
	case kind == "o" && id == "dustRedstone", id == "minecraft:redstone":
		return "redstone"
	case kind == "i" && meta != "0":
		return id + ":" + meta
	}
	return id
}

// ntnhified is the recipe of a thing the way NTNH would have it.
func (it *vehItem) ntnhified(b *nameBook) *vehItem { return it.ntnhAs(b, ntnhNow) }

// ntnhBefore tells whether now is what an older launcher made of it.
func (it *vehItem) ntnhBefore(b *nameBook, now *vehItem) bool {
	for v := ntnhNow - 1; v >= 3; v-- {
		if now.sameRecipe(it.ntnhAs(b, v)) {
			return true
		}
	}
	return false
}

// The rules by version, so that recipes from an older one are known and brought up to date:
// 3 the first, 4 springs and spark plugs stay, 5 one plug for each piston, 6 the counts of the real engines, 7 instruments.
const ntnhNow = 7

var ntnhGauge = []string{"minecraft:glass_pane:1", "hbm:item.crt_display:1", steelPlate + ":1"}

func (it *vehItem) ntnhAs(b *nameBook, version int) *vehItem {
	if it.Kind == "Instruments" && version >= 7 {
		n := *it
		n.Common = [][]string{slices.Clone(ntnhGauge)}
		return &n
	}
	rules := []map[string]map[string]swapTo{ntnhFor}
	if version <= 5 {
		rules = append([]map[string]map[string]swapTo{halfPistons}, rules...)
	}
	if version <= 3 {
		rules = append([]map[string]map[string]swapTo{ntnhWas}, rules...)
	}
	use := it.made()
	fix := func(l [][]string) [][]string {
		out := make([][]string, len(l))
		for i, r := range l {
			out[i] = []string{}
			at, sum := map[string]int{}, map[string]int{}
			for _, s := range r {
				j := strings.LastIndexByte(s, ':')
				n, err := strconv.Atoi(s[j+1:])
				if j < 0 || err != nil {
					out[i] = append(out[i], s)
					continue
				}
				id := s[:j]
				k := b.plainIngredient(id)
				var t swapTo
				ok := false
				for i := 0; i < len(rules) && !ok; i++ {
					if t, ok = rules[i][use][k]; !ok {
						t, ok = rules[i][""][k]
					}
				}
				// Only what this version of NTNH has. Before the first start of the game the launcher cannot tell.
				if kind, x, meta := b.lookup(t.id); ok && t.id != "" && (b.at.IsZero() || b.key[kind+"\t"+x+"\t"+meta] != "") {
					id, n = t.id, t.amount(n)
				}
				if p, twice := at[id]; twice {
					sum[id] += n
					out[i][p] = id + ":" + strconv.Itoa(sum[id])
					continue
				}
				at[id], sum[id] = len(out[i]), n
				out[i] = append(out[i], id+":"+strconv.Itoa(n))
			}
			set := func(id string, n int) {
				if p, ok := at[id]; ok && n > 0 {
					out[i][p] = id + ":" + strconv.Itoa(n)
				}
			}
			if version == 5 && use == forEngine {
				set(ivSparkPlug, sum[enginePiston])
			} else if e, ok := realEngines[it.Pack+":"+it.Sys]; ok && version >= 6 {
				set(enginePiston, e[0])
				set(ivSparkPlug, e[1])
			}
		}
		return out
	}
	n := *it
	n.Common = fix(it.Common)
	n.Variants = slices.Clone(it.Variants)
	for i, v := range n.Variants {
		n.Variants[i].Extra = fix(v.Extra)
	}
	return &n
}

// vehRecipe is what one thing is to be made from. No common list means the pack's version.
type vehRecipe struct {
	Pack   string                `json:"pack"`
	Sys    string                `json:"sys"`
	Common [][]string            `json:"common"`
	Extra  map[string][][]string `json:"extra"`
}

func (it *vehItem) recipe() vehRecipe {
	r := vehRecipe{Pack: it.Pack, Sys: it.Sys, Common: it.Common, Extra: map[string][][]string{}}
	for _, v := range it.Variants {
		r.Extra[v.Sub] = v.Extra
	}
	return r
}

type ntnhPlan struct {
	Todo []vehRecipe `json:"todo"` // still the pack's
	Done []vehRecipe `json:"done"` // NTNH's already
	Own  int         `json:"own"`  // changed by the player in another way
	Old  bool        `json:"old"`  // an older launcher did it, in a way that is different now
}

func (a *App) ntnhPlan() (*ntnhPlan, error) {
	mine, packs, err := a.vehEdits()
	if err != nil {
		return nil, err
	}
	b, p := a.names(), &ntnhPlan{Todo: []vehRecipe{}, Done: []vehRecipe{}}
	for _, raw := range a.vehiclePacks() {
		def, now := raw.laid(packs[raw.Pack][raw.Sys]), raw.laid(mine[raw.Pack][raw.Sys])
		to := def.ntnhified(b)
		switch {
		case to.sameRecipe(def):
		case now.sameRecipe(to):
			p.Done = append(p.Done, to.recipe())
		case now.sameRecipe(def):
			p.Todo = append(p.Todo, to.recipe())
		case def.ntnhBefore(b, now):
			p.Todo, p.Old = append(p.Todo, to.recipe()), true
		default:
			p.Own++
		}
	}
	if s, err := os.ReadFile(a.disk(ntnhScript)); len(p.Done) > 0 && hasParts(a.vehiclePacks()) && (err != nil || string(s) != ntnhParts) {
		p.Old, p.Todo, p.Done = true, append(p.Todo, p.Done...), []vehRecipe{}
	}
	return p, nil
}

// vehiclesSet saves many recipes at once, or none of them.
func (a *App) vehiclesSet(l []vehRecipe) error {
	if len(l) == 0 || len(l) > 20000 {
		return errors.New("There is nothing to change.")
	}
	all := a.vehiclePacks()
	mine, packs, err := a.vehEdits()
	if err != nil {
		return err
	}
	for _, r := range l {
		if err := vehiclePut(all, mine, packs, r); err != nil {
			return err
		}
	}
	return a.vehFinish(all, mine, packs)
}
