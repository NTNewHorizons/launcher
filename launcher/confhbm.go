package main

import (
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// HBM's Nuclear Tech Mod names its settings by code words. These are the names players know from the game.

var hbmMachines = map[string]string{
	"centrifuge": "Centrifuge", "HEToRFConverter": "HE to RF Converter", "RFToHEConverter": "RF to HE Converter",
	"dieselgen": "Diesel Generator", "radar": "Radar", "radar_large": "Large Radar", "radialengine": "Radial Performance Engine",
	"forcefield": "Forcefield Emitter", "rotaryfurnace": "Rotary Furnace", "icfLaser": "ICF Laser", "firebox": "Firebox",
	"heatingoven": "Heating Oven", "ashpit": "Ashpit", "stirling": "Stirling Engine", "crucible": "Crucible", "boiler": "Boiler",
	"boilerIndustrial": "Industrial Boiler", "moxer": "Moxer", "waterpump": "Groundwater Pump", "condenser": "Steam Condenser",
	"condenserTowerSmall": "Auxiliary Cooling Tower", "condenserTowerLarge": "Cooling Tower", "condenserPowered": "High-Power Steam Condenser",
	"radiator": "Steam Radiator", "steamengine": "Steam Engine", "steamturbineIndustrialMk2": "Industrial Steam Turbine",
	"steamturbineLeviathan": "Leviathan Steam Turbine", "derrick": "Oil Derrick", "pumpjack": "Pumpjack",
	"frackingtower": "Hydraulic Fracking Tower", "mhd-turbine": "MHD Turbine",
}

// Demos for people who add their own content to HBM. The page is for changing what is there, so it leaves them out.
var modderFiles = map[string]bool{"config/hbmConfig/hbmFluidTypes.json": true, "config/hbmConfig/hbmMats.json": true, "config/hbmConfig/hbmShapes.json": true}

var hbmTopics = map[string]string{"17_dims": "Dimensions", "528": "528 mode", "10_dangerous_drops": "Dangerous drops"}

var hbmNames = map[string]string{"HE_Used": "HE used", "RF_Created": "RF made", "RF_Used2": "RF used", "HE_Created2": "HE made", "inputDecay2": "Input decay",
	"powerCap": "Power storage", "maxPower": "Power storage", "heatCap": "Heat storage", "maxHeat": "Heat storage", "fuelCap": "Fuel tank size", "steamCap": "Steam tank size",
	"ldsCap": "Spent steam tank size", "timeToProcess": "Time per job", "diffusion": "Heat intake speed", "consumption": "Power use", "powerConsumption": "Power use",
	"burnTimeMult": "Burn time multiplier", "delay": "Delay between strokes"}

var hbmNotes = map[string]string{
	"inputTankSize":  "How much it can hold on the way in, in mB. 1000 mB is one bucket.",
	"outputTankSize": "How much it can hold on the way out, in mB. 1000 mB is one bucket.",
	"steamCap":       "How much steam it can hold, in mB.", "ldsCap": "How much spent steam it can hold, in mB.", "fuelCap": "How much fuel it can hold, in mB.",
	"efficiency": "How much of the energy you get out. 1 is 100%, 0.5 is half.", "powerCap": "In HE.", "maxPower": "In HE.", "consumption": "In HE.", "powerConsumption": "In HE.",
	"heatCap": "In TU.", "maxHeat": "In TU.", "timeToProcess": "In ticks. 20 ticks is one second, so lower is faster.", "delay": "In ticks. 20 ticks is one second, so lower is faster.",
	"diffusion": "How fast it takes in heat from what is below it. Higher is faster.", "radarRange": "In blocks.", "radarLargeRange": "In blocks.",
}

var hbmFiles = map[string][2]string{
	"hbm.cfg": {"Main settings", "World, ores, nukes, mobs, radiation and more"}, "hbmConfig/hbmMachines.json": {"Machines", "Tank sizes, power and speed. These are all the machines HBM lets you tune"},
	"hbmConfig/hbmServer.json": {"Weapons and rules", "Gun and turret damage, conveyors, crates"}, "hbmConfig/hbmClient.json": {"Display", "What you see and hear"},
	"hbmConfig/hbmItemPools.json": {"Loot", "What crates and structures hold"}, "hbmConfig/hbmCustomMachines.json": {"Custom machines", "Machines that the pack adds itself"},
	"hbmRecipes/hbmCustomMachines.json": {"Custom machine recipes"}, "hbmConfig/hbmArmor.json": {"Armor protection"}, "hbmConfig/hbmFallout.json": {"What fallout does to blocks"},
	"hbmConfig/hbmFluidTraits.json": {"Fluid properties"}, "hbmConfig/hbmRadResist.json": {"Radiation protection"},
}

var hbmRecipes = map[string]string{
	"PUREX":               "PUREX",
	"VacRefinery":         "Vacuum Refinery",
	"SuperComputer":       "Supercomputer",
	"Crystallizer":        "Ore Acidizer",
	"Combination":         "Combination Oven",
	"Coker":               "Coker Unit",
	"Fractions":           "Fractioning Tower",
	"Pyrolysis":           "Pyrolysis Oven",
	"Liquefactor":         "Industrial Liquefaction Machine",
	"Solidifier":          "Industrial Solidification Machine",
	"Hydrotreating":       "Hydrotreater",
	"Reforming":           "Catalytic Reformer",
	"Alkylation":          "Alkylation Unit",
	"ArcFurnace":          "Electric Arc Furnace",
	"ArcWelder":           "Arc Welder",
	"AmmoPress":           "Ammo Press",
	"AssemblyMachine":     "Assembly Machine",
	"ChemicalPlant":       "Chemical Plant",
	"Cryodistillator":     "Cryogenic Distillation Machine",
	"ElectrolyzerFluid":   "Electrolysis Machine (fluids)",
	"ElectrolyzerMetal":   "Electrolysis Machine (metals)",
	"ExposureChamber":     "Exposure Chamber",
	"Mixer":               "Industrial Mixer",
	"PrecisionAssembly":   "Precision Assembly Machine",
	"Press":               "Burner Press",
	"Refinery":            "Oil Refinery",
	"RockMill":            "Rock Mill",
	"RotaryFurnace":       "Rotary Furnace",
	"Soldering":           "Soldering Station",
	"VacuumCircuit":       "Vacuum Solderer",
	"Irradiation":         "RBMK Irradiation Channel",
	"PlasmaForge":         "Plasma Forge",
	"BlastFurnace":        "Blast Furnace",
	"BlastFurnaceLegacy":  "Blast Furnace (legacy)",
	"Breeder":             "Breeding Reactor",
	"Cracking":            "Catalytic Cracking",
	"Fuelpool":            "Spent Fuel Pool",
	"ParticleAccelerator": "Particle Accelerator",
	"CrucibleSmelting":    "Crucible Smelting",
	"SpaceAssembler":      "Space Assembler",
}

func upFirst(s string) string {
	if s == "" {
		return s
	}
	c, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(c)) + s[n:]
}

var numList = regexp.MustCompile(`^\[\s*-?\d[\d.eE+-]*(\s*,\s*-?\d[\d.eE+-]*)*\s*\]$`)

func numsShown(raw string) string {
	l := strings.Split(strings.Trim(raw, "[] \r\n\t"), ",")
	for i := range l {
		l[i] = strings.TrimSpace(l[i])
	}
	return strings.Join(l, ", ")
}

var burnKey = regexp.MustCompile(`^(time|heat)([A-Z]\w+)$`)

func nameHBM(p string, parts []string, it *confItem) {
	k := parts[len(parts)-1]
	switch p {
	case "config/hbmConfig/hbmMachines.json":
		if len(parts) < 2 {
			return
		}
		if n := hbmMachines[parts[0]]; n != "" {
			it.Section = n
		}
		if _, x, ok := strings.Cut(k, ":"); ok {
			k = x
		}
		it.Note = hbmNotes[k]
		if n := hbmNames[k]; n != "" {
			it.Name = n
		}
		if len(parts) == 3 && strings.HasSuffix(parts[1], "burnModule") {
			if m := burnKey.FindStringSubmatch(k); m != nil {
				fuel := strings.Replace(m[2], "Balefie", "Balefire", 1)
				it.Name = fuel + map[string]string{"time": " burn time", "heat": " heat"}[m[1]]
				it.Note = "1 is normal, 2 is double."
			}
		}
	case "config/hbmConfig/hbmServer.json":
		first, _, _ := strings.Cut(k, "_")
		it.Section = map[string]string{"GUN": "Gun damage", "TURRET": "Turret damage", "MINE": "Mine damage", "MELEE": "Power armor damage", "RANGED": "Power armor damage"}[first]
		if it.Section == "" {
			it.Section = "Rules"
		}
	}
}

func (a *App) titleHBM(f *confFile) {
	f.Title = f.Name
	if !strings.HasPrefix(f.Name, "hbm") {
		return
	}
	dir, base := path.Split(f.Name)
	plain := strings.TrimPrefix(base, "_")
	if t, ok := hbmFiles[dir+plain]; ok {
		f.Title, f.Hint = t[0], t[1]
	} else if dir != "" {
		k := strings.TrimPrefix(strings.TrimSuffix(plain, path.Ext(plain)), "hbm")
		if f.Title = hbmRecipes[k]; f.Title == "" {
			f.Title = human(k)
		}
	}
	if dir != "" && strings.HasSuffix(plain, ".json") {
		f.Example = base != plain
		f.Twin = !f.Example && !f.Pack && exists(a.disk("config/"+dir+"_"+plain))
	}
}

// confSwitch turns one of HBM's example files into a real one, or puts the real one away again.
func (a *App) confSwitch(p string, on bool) error {
	dir, base := path.Split(p)
	plain := strings.TrimPrefix(base, "_")
	if dir != "config/hbmConfig/" && dir != "config/hbmRecipes/" || !exists(a.disk(dir+"_"+plain)) || exists(a.pristinePath(dir+plain)) {
		return errors.New("That file cannot be switched.")
	}
	real := a.disk(dir + plain)
	if on == exists(real) {
		return nil
	}
	if on {
		b, err := os.ReadFile(a.disk(dir + "_" + plain))
		if err != nil {
			return err
		}
		return a.confSave(dir+plain, b)
	}
	a.forgetOpenEdit(dir + plain)
	return moveFile(real, a.own("removed", fmt.Sprintf("%d-%s", time.Now().Unix(), plain)))
}
