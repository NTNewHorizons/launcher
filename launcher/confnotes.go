package main

import (
	"regexp"
	"strings"
)

// Many settings come without an explanation, or with a wrong one. These were read out of the mods' own source code.
// A name or note that is left empty stays as it was.

type told struct{ name, note string }

const unused = "Does nothing. The mod does not use this setting."

var hbmTold = map[string]told{
	// Radiation
	"AMBIENT_00_nether": {"Radiation in the Nether", ""}, "FOG_00_threshold": {"Fog: radiation needed", "How much radiation (in RADs) an area needs before fog appears."},
	"FOG_01_threshold": {"Fog: chance", "1 in this many, every second. Higher is less fog."}, "RADWORLD_00_toggle": {"Radiation changes blocks", "Whether high radiation kills grass and changes other blocks."},
	"RADWORLD_01_amount": {"Block changes: speed", "How many blocks radiation can change per tick."}, "RADWORLD_02_minimum": {"Block changes: radiation needed", "How much radiation (in RADs) an area needs before blocks change."},
	"RADWORLD_03_regrow": {"Dead grass turns to dirt", "Whether dead grass and mycelium turn into dirt over time."},
	// Hazards: the mod's own text has these the wrong way around
	"HAZ_00_disableAsbestos": {"", "True means asbestos is harmless."}, "HAZ_01_disableCoaldust": {"Disable coal dust", "True means coal dust is harmless."},
	"HAZ_01_disableNeutrons": {"Disable neutron radiation", "True means items do not become radioactive from neutrons."}, "HAZ_02_disableHot": {"Disable hot items", "True means hot items do not burn you."},
	"HAZ_03_disableExplosive": {"Disable explosive items", "True means items that explode when on fire do not."}, "HAZ_04_disableHydroactive": {"Disable items that react to water", "True means items that explode when wet do not."},
	"HAZ_05_disableBlinding": {"Disable blinding items", "True means bright items do not blind you."}, "HAZ_06_disableFibrosis": {"Disable fibrosis", "True means dust does not damage your lungs."},
	// General
	"1.20_enableGuns": {"", "False stops NTM guns from firing."}, "8.07_telekinesisPotionID": {"", unused}, "LBSM_fullSchrab": {"", unused},
	"12.R02.1_rampantScoutSpawnThresh": {"Rampant scout spawn: soot needed", ""}, "12.R02.2_rampantScoutSpawnChance": {"Rampant scout spawn: rarity", ""},
}

// machine.setting, or only the setting where it means the same everywhere
var machineTold = map[string]told{
	"HE_Used": {"", "How much HE goes in for each amount of RF."}, "RF_Created": {"", "How much RF comes out for it."},
	"RF_Used2": {"", "How much RF goes in for each amount of HE."}, "HE_Created2": {"", "How much HE comes out for it."},
	"inputDecay2":                    {"Power lost while waiting", "Share of the stored power lost every tick. 0 is none, 0.05 is 5%."},
	"radar.radarBuffer":              {"Lowest target", "How many blocks above the radar something must be to show up."},
	"radar.radarAltitude":            {"Lowest place for the radar", "The radar only works at this height (Y) or above."},
	"radar.generateChunks":           {"Create new land for the map", "Lets the radar map load and create land nobody has been to. Can cause lag."},
	"radialengine.pistonGenExponent": {"Bonus for more pistons", "1 means twice the pistons give twice the power. Higher rewards more pistons."},
	"radialengine.shutUp":            {"Silent engine", "True turns off the engine's noise."},
	"forcefield.baseConsumption":     {"Power use", "In HE per tick, without upgrades."}, "forcefield.radiusConsumption": {"Extra power per radius upgrade", "In HE per tick."},
	"forcefield.shieldConsumption": {"Extra power per shield upgrade", "In HE per tick."}, "forcefield.baseRadius": {"Radius", "In blocks, without upgrades."},
	"forcefield.radiusUpgrade": {"Radius per upgrade", "Blocks added by each radius upgrade."}, "forcefield.shieldUpgrade": {"Strength per upgrade", "Shield strength added by each shield upgrade."},
	"forcefield.cooldownModifier": {"Time to come back after breaking", "1 is normal. Higher is longer."}, "forcefield.healthRegenModifier": {"Shield repair speed", "1 is normal, 2 is double."},
	"icfLaser.capacitorPower": {"Power per capacitor", "In HE. Each further capacitor adds less than the one before."}, "icfLaser.turboPower": {"Power per turbocharger", "In HE. Each further turbocharger adds less than the one before."},
	"baseHeat": {"Heat output", "In TU per tick with plain fuel. The fuel settings below multiply it."}, "burnTimeMult": {"", "How long all fuel lasts. 1 is normal, 2 is double."},
	"heatingoven.heatPullEff": {"Heat kept from below", "How much of the heat it takes from below it keeps. 1 is all of it, 0.5 is half."},
	"ashpit.thresholdWood":    {"Wood ash per item", "How much has to burn for one wood ash. Lower gives more ash."}, "ashpit.thresholdCoal": {"Coal ash per item", "How much has to burn for one coal ash. Lower gives more ash."},
	"ashpit.thresholdMisc": {"Other ash per item", "How much has to burn for one ash from other fuel. Lower gives more ash."}, "ashpit.thresholdFly": {"Fly ash per item", "How much fly ash has to build up for one item. Lower gives more."},
	"ashpit.thresholdSoot":   {"Fine soot per item", "How much soot has to build up for one item. Lower gives more."},
	"stirling.maxHeatNormal": {"Most heat, normal engine", "In TU. More than this makes it spin too fast and break."}, "stirling.maxHeatSteel": {"Most heat, heavy engine", "In TU. More than this makes it spin too fast and break."},
	"stirling.overspeedLimit": {"Time before it breaks", "How long it can take too much heat before it throws its gear, in ticks. 20 ticks is one second."},
	"crucible.recipeCapacity": {"Room for the recipe", "In material units. An ingot is 72, a block is 648."}, "crucible.wasteCapacity": {"Room for other metals", "In material units. An ingot is 72, a block is 648."},
	"crucible.processHeat": {"Heat per item", "How much heat (TU) it takes to melt one item. Lower is faster."}, "boiler.canExplode": {"", "Whether it blows up when it gets hot and its steam cannot leave."},
	"moxer.inpCapacity":      {"Room for materials", "In material units. An ingot is 72, a block is 648."},
	"waterpump.groundHeight": {"Highest place for a pump", "Pumps only work at this height (Y) or below."}, "waterpump.groundDepth": {"Ground needed below", "How many blocks deep the ground under the pump is checked. It needs to be dirt, sand or the like."},
	"waterpump.steamSpeed": {"Steam pump speed", "Water per tick, in mB."}, "waterpump.electricSpeed": {"Electric pump speed", "Water per tick, in mB."},
	"pumpjack.oilMultiplier": {"", "Compared with the oil derrick. 1.5 is half again as much."}, "pumpjack.gasMultiplier": {"", "Compared with the oil derrick. 0.5 is half as much."},
	"pumpjack.drainChanceMultiplier": {"How fast oil runs out", "Compared with the oil derrick. 0.5 means a deposit lasts twice as long."},
	"frackingtower.solutionRequired": {"Fracking solution used", "In mB for each stroke."}, "frackingtower.destructionRange": {"Damage range", "How far around the tower the ground gets ruined by oil, in blocks."},
	"mhd-turbine.minimumPlasma": {"Plasma energy needed", "Below this much the turbine makes nothing."},
}

var rulesTold = map[string]told{
	"AUTOCAL_MAX_CLOCK": {"Autocal: top clock speed", "The fastest clock speed a script may ask for."}, "MAX_BUFFER_LENGTH": {"Autocal: longest line", "How many characters a script line or its buffer can hold."},
	"MAX_STACK_SIZE": {"Autocal: script stack size", "How many values a script can have on its stack. Not about item stacks."}, "CONVEYOR_CRAM_MAX": {"Most items on one conveyor", "How many items fit on one conveyor block before it counts as full."},
	"CONVEYOR_CRAM_EXPLODE": {"", unused}, "CRATE_KEEP_CONTENTS": {"Crates keep their items", "Whether a crate keeps its items when you break it. False drops them."},
	"CRATE_OPEN_HELD": {"Open crates in your hand", "Right-click opens the crate you hold, and sneaking places it."}, "DAMAGE_COMPATIBILITY_MODE": {"", "Makes guns use the game's normal damage. Only turn it on if guns do not work with another mod."},
	"DEBUG_PORT_VIEW": {"Show machine ports", "Marks where machines connect. For finding problems."}, "ENABLE_MKU": {"MKU disease", "Whether the MKU disease exists. It spreads between players and items and kills after three hours."},
	"ENTITY_TAINT_TRAILS": {"Tainted mobs leave taint", "Whether tainted mobs spread taint where they walk."}, "ITEM_HAZARD_DROP_TICKRATE": {"Check dropped dangerous items", "How often, in ticks. Higher is less work for the PC, but slower reactions."},
	"STRUCTURE_DEBUG": {"", "For people who build structures. Leave it off to play."}, "ULTRA_LARP_MODE": {"Doors need redstone", "True means NTM's big doors no longer open by hand."},
	"MELEE_NCRPA_LARGE_MULT": {"NCR armor: against big mobs", "Multiplies its melee damage."}, "MELEE_NCRPA_SWEEP_DAMAGE": {"NCR armor: sweep", ""}, "MELEE_NCRPA_SWINGS_DAMAGE": {"NCR armor: swings", ""},
	"MELEE_RPA_LARGE_MULT": {"Remnants armor: against big mobs", "Multiplies its melee damage."}, "MELEE_RPA_SLAP_DAMAGE": {"Remnants armor: slap", ""}, "MELEE_RPA_SWINGS_DAMAGE": {"Remnants armor: swings", ""},
	"RANGED_NCRPA_DAMAGE": {"NCR armor: gun", ""}, "MINE_AP_DAMAGE": {"AP mine", ""}, "MINE_HE_DAMAGE": {"HE mine", ""}, "MINE_SHRAP_DAMAGE": {"Shrapnel mine", ""}, "MINE_NAVAL_DAMAGE": {"Naval mine", ""}, "MINE_NUKE_DAMAGE": {"Nuclear mine", ""},
}

var displayTold = map[string]told{
	"AUDIO_SHIP_HUM_VOLUME": {"Space station hum", "Volume. 0 is silent, 1 is full."}, "BADGES_HUD": {"Challenge badges", "Shows a badge on screen while a hard mode such as 528 is on."}, "COOLING_TOWER_PARTICLES": {"Cooling tower steam", ""},
	"DODD_RBMK_DIAGNOSTIC": {"Machine info under the crosshair", "Shows details such as heat when you look at a machine or RBMK column."}, "GEIGER_OFFSET_HORIZONTAL": {"Geiger counter: move sideways", "In pixels."}, "GEIGER_OFFSET_VERTICAL": {"Geiger counter: move up or down", "In pixels."},
	"GUN_ANIMATION_SPEED": {"", "1 is normal, 2 is double. Only how it looks."}, "GUN_ANIMS_LEGACY": {"Old gun animations", ""}, "GUN_MODEL_FOV": {"Guns follow your field of view", "False keeps guns the same size on screen."}, "GUN_VISUAL_RECOIL": {"Gun recoil on screen", ""},
	"INFO_OFFSET_HORIZONTAL": {"Info messages: move sideways", "In pixels."}, "INFO_OFFSET_VERTICAL": {"Info messages: move up or down", "In pixels."}, "INFO_POSITION": {"Info messages: place", "0 is top left, 1 top right, 2 right of the crosshair, 3 left of it."},
	"ITEM_TOOLTIP_SHOW_CUSTOM_NUKE": {"Tooltip: custom nuke values", "Shows what an item adds to the custom nuke."}, "ITEM_TOOLTIP_SHOW_OREDICT": {"Tooltip: ore dictionary names", "Shows an item's ore dictionary names, mostly useful for recipes."}, "MAIN_MENU_WACKY_SPLASHES": {"Silly texts on the main menu", ""},
	"NEI_HIDE_SECRETS": {"Hide secret recipes in NEI", ""}, "NUKE_HUD_FLASH": {"Nuke flash", "The white flash when a nuke goes off."}, "NUKE_HUD_SHAKE": {"Nuke screen shake", ""}, "RENDER_CABLE_HANG": {"Sagging power lines", "False draws them straight, which is faster."},
	"RENDER_HELIOSTAT_BEAM_LIMIT": {"Most solar mirror beams", "How many beams are drawn at each solar boiler."}, "RENDER_REBAR_LIMIT": {"Most concrete fills in rebar", "How many rebar blocks show their concrete at once."}, "RENDER_REBAR_SIMPLE": {"Simple rebar", "Draws less detail, which is faster."},
	"RENDER_REEDS": {"Reeds reach the water floor", "False draws only their top part."}, "SHOW_BLOCK_META_OVERLAY": {"Block name and number under the crosshair", "For finding problems."}, "TOOL_HUD_INDICATOR_X": {"Tool ability icon: move sideways", "In pixels."}, "TOOL_HUD_INDICATOR_Y": {"Tool ability icon: move up or down", "In pixels."},
}

var otherTold = map[string]map[string]told{
	"config/ntnhcore.cfg": {
		"enable_fastequip": {"Fast equip", "Right-click armor to put it on, from the hotbar or inside your inventory."}, "enable_grassisannoying": {"Hit through grass", "Lets you hit mobs through grass and other plants."},
		"enable_whitelistdementianomore": {"Whitelist fix", "For servers in offline mode: players you add to the whitelist stay recognized."}, "enable_coloredhearts": {"Colored hearts", "Shows health above 10 hearts in colors, with poison and wither tints."},
		"enable_betterplacement": {"Better placement", "Places blocks faster while you move the cursor along."}, "enable_gravitygunfix": {"Gravity gun fix", "Makes the gravity gun break and place blocks, so machines and multiblocks do not get ruined."},
		"isHotbarFastEquipEnabled": {"From the hotbar", ""}, "isInventoryFastEquipEnabled": {"From the inventory", ""}, "isModEnabled": {"Hit mobs through grass", ""}, "hideBlockOutline": {"Hide the block outline", "Only while you aim at a mob through grass."},
	},
	"config/prospectingcraft.cfg": {
		"unknownOreColor": {"Ore without its own color", ""}, "unsurveyedColor": {"Not surveyed yet", "The color of places you have not surveyed."}, "oreOpacityPercent": {"How solid ore colors are", "In percent. Lower shows more of the map below."},
		"unsurveyedOpacity": {"How solid unsurveyed places are", "0 is invisible, 255 is solid."},
	},
}

var surveyKey = regexp.MustCompile(`^(base|steel|desh)([A-Z]\w+)$`)
var surveyTold = map[string]told{
	"BlocksPerStrengthBand": {"ore per shade", "How many more ore blocks a spot needs to get the next shade."}, "StrengthBands": {"number of shades", "In how many shades the map shows how much ore is there. More is more precise. Desh always shows it exactly."},
	"CellSize": {"square size", "How big each square on the map is, in blocks. Smaller is more precise."}, "ReadingRadius": {"search radius", "How far around the middle of each square ore is counted, in blocks."},
	"TooltipLimit": {"ores listed", "How many different ores show when you point at a spot."},
}

var pamPlants = strings.NewReplacer("bambooshoot", "bamboo shoot", "bellpepper", "bell pepper", "brusselsprout", "brussels sprout", "cactusfruit", "cactus fruit", "chilipepper", "chili pepper", "curryleaf", "curry leaf", "peas", "pea", "oats", "oat",
	"sesameseeds", "sesame", "spiceleaf", "spice leaf", "sweetpotato", "sweet potato", "waterchestnut", "water chestnut", "whitemushroom", "white mushroom", "wintersquash", "winter squash")

// Pam's mods write their settings as one long word.
var pamEnd = regexp.MustCompile(`seeddropfromgrass$`)
var pamWords = strings.NewReplacer("aroma1997sdimensionalworld", " aroma's dimensional world ", "twilightforest", " twilight forest ", "coniferous", " coniferous ", "temperate", " temperate ", "tropical", " tropical ",
	"glowflowers", " glowflowers ", "glowflower", " glowflower ", "nethertree", " nether tree ", "nethergarden", " nether garden ", "netherglowflower", " nether glowflower ", "grapefruittree", "grapefruit tree ", "starfruittree", "starfruit tree ", "vanillabeantree", "vanilla bean tree ", "rightclickmatureshowcrophearts", "hearts on ripe crops", "rightclickmatureshowfruithearts", "hearts on ripe fruit",
	"rightclickharvestcrop", "right-click to harvest crops", "fruittree", " fruit tree ",
	"rightclickharvest", "right-click to harvest ", "rightclickmatureshow", "right-click ripe shows ", "enablelistallwaterfreshwater", "fresh water counts as water", "enablelistallwatervanillawaterbucket", "water bucket counts as water",
	"enablesaltfromwaterbucketrecipe", "salt from a water bucket", "enabletofuasmeatinrecipes", "tofu works as meat", "enabletofuasmilkinrecipes", "tofu works as milk", "enablecropitemsasseeds", "plant crops directly",
	"enablecroptoseedrecipe", "craft crops into seeds", "enablecropspecialplanting", "special planting rules for crops", "enableharvestcraftfish", "harvestcraft fish", "marketblockrecipeitem", "market block recipe",
	"fishtrapbaitrecipeamount", "fish trap bait per recipe", "fruitbaitrecipeamount", "fruit bait per recipe", "grainbaitrecipeamount", "grain bait per recipe", "veggiebaitrecipeamount", "veggie bait per recipe",
	"freshmilkfrombucket", "fresh milk per bucket", "freshwaterfrombucket", "fresh water per bucket", "marketcurrency", "currency for ", "marketsell", "sells ", "candlelight", "candle light ", "candlerecipe", "candle recipe ",
	"meatymealsaturation", "meaty meal saturation", "mealsaturation", "meal saturation", "snacksaturation", "snack saturation", "cropsaturation", "crop saturation ", "cropfood", "crop food ", "seedrarity", "seed rarity",
	"cropsdrop", "crops drop ", "gardensdrop", "gardens drop ", "gardendrop", "garden drop ", "sheepdrop", "sheep drop ", "squiddrop", "squid drop ", "gardenspread", "garden spread ", "spread", " spread ", "enable", "", "market", "price of ", "beehive", "beehive ", "garden", " garden ", "tree", " tree ")

func pamName(raw string) string {
	s := strings.ToLower(raw)
	if pamEnd.MatchString(s) {
		return upFirst(pamPlants.Replace(pamEnd.ReplaceAllString(s, ""))) + " seeds from grass"
	}
	price := strings.HasPrefix(s, "market") && strings.HasSuffix(s, "price")
	if price {
		s = strings.TrimSuffix(s, "price")
	}
	s = pamWords.Replace(s)
	for _, w := range []string{"generation", "gen", "rarity", "rate", "restore", "level", "amount", "saplings", "hearts"} {
		if t := strings.TrimSuffix(s, w); t != s && t != "" {
			s = t + " " + w
			break
		}
	}
	if strings.HasSuffix(s, " gen") {
		s += "eration"
	}
	return upFirst(strings.Join(strings.Fields(s), " "))
}

func (it *confItem) tell(t told) {
	if t.name != "" {
		it.Name = t.name
	}
	if t.note != "" {
		it.Note = t.note
	}
}

// explain fills in what a mod leaves out. raw is the setting's own name, group the part of the file it is in.
func (it *confItem) explain(p, group, raw string) {
	if _, x, ok := strings.Cut(raw, ":"); ok && len(raw)-len(x) <= 4 {
		raw = x
	}
	switch p {
	case "config/hbm.cfg":
		it.tell(hbmTold[raw])
	case "config/hbmConfig/hbmMachines.json":
		it.tell(machineTold[raw])
		it.tell(machineTold[group+"."+raw])
	case "config/hbmConfig/hbmClient.json":
		it.tell(displayTold[raw])
	case "config/hbmConfig/hbmServer.json":
		for _, x := range []string{"GUN_", "TURRET_"} {
			if strings.HasPrefix(raw, x) {
				it.Name = human(strings.TrimSuffix(strings.TrimPrefix(raw, x), "_DAMAGE"))
				it.About = map[string]string{"GUN_": "Damage of each shot before armor. The ammo changes it further.", "TURRET_": "Damage of each shot before armor."}[x]
			}
		}
		it.tell(rulesTold[raw])
	case "config/harvestcraft.cfg", "config/harvestthenether.cfg":
		if it.Note == "" {
			it.Name = pamName(raw)
		}
	default:
		it.tell(otherTold[p][raw])
		if x := map[string]string{"Gsakit": "Other", "Surveyaccuracy": "Survey accuracy", "Surveymapcolors": "Ore colors on the map", "Surveymapstyle": "Map look"}[it.Section]; x != "" {
			it.Section = x
		}
		if m := surveyKey.FindStringSubmatch(raw); m != nil && p == "config/prospectingcraft.cfg" {
			t := surveyTold[m[2]]
			t.name = map[string]string{"base": "Basic", "steel": "Steel", "desh": "Desh"}[m[1]] + ": " + t.name
			it.tell(t)
		}
	}
}

// Short forms that read wrong in small letters.
var shortForms = map[string]string{"id": "ID", "ids": "IDs", "p2p": "P2P", "rbmk": "RBMK", "nei": "NEI", "hud": "HUD", "fov": "FOV", "gl": "GL", "rtg": "RTG", "rtgs": "RTGs", "fps": "FPS", "xp": "XP", "tnt": "TNT", "gui": "GUI", "ui": "UI", "dps": "DPS", "npc": "NPC", "pvp": "PvP", "url": "URL", "api": "API", "uuid": "UUID", "uuids": "UUIDs", "opengl": "OpenGL", "npcs": "NPCs"}

// joined keeps short forms together that human would cut apart, such as IDs and P2P.
var joined = strings.NewReplacer("UUIDs", "Uuids", "UUID", "Uuid", "IDs", "Ids", "P2P", "P2p", "RTGs", "Rtgs", "NPCs", "Npcs", "OpenGL", "Opengl", "NoErrorGLContext", "NoErrorGlContext", "NoErrorGContext", "NoErrorGlContext")
