package main

import (
	"reflect"
	"testing"
)

func TestNtnhify(t *testing.T) {
	a := &App{root: t.TempDir()}
	b := a.names()
	for _, c := range []struct {
		it        vehItem
		from, out []string
	}{
		{vehItem{Kind: "Vehicles", Sys: "car"}, []string{"mts:mtsofficialpack.plating:36", "tags:ingots/iron:4", "minecraft:iron_ingot:2", "mts:mtsofficialpack.metaltube:5", "minecraft:lever:1"}, []string{"hbm:item.plate_steel:36", "hbm:item.ingot_steel:6", "hbm:item.pipe:30:3", "minecraft:lever:1"}},
		{vehItem{Kind: "Vehicles", Sys: "kite", air: true}, []string{"mts:mtsofficialpack.plating:36", "mts:mtsofficialpack.screws:8"}, []string{"hbm:item.plate_aluminium:36", "hbm:item.bolt:30:8"}},
		{vehItem{Kind: "Parts", Sys: "mg", typ: "gun_fixed"}, []string{"oredict:ingotIron:2"}, []string{"hbm:item.ingot_weaponsteel:2"}},
		{vehItem{Kind: "Parts", Sys: "v8", typ: "engine_car"}, []string{"minecraft:obsidian:8", "minecraft:blaze_powder:8"}, []string{"hbm:item.ingot_tungsten:8", "hbm:item.coil_tungsten:2"}},
		{vehItem{Kind: "Parts", Sys: "v6", typ: "engine_car"}, []string{"mts:mtsofficialpack.sparkplug:6", "mts:mtsofficialpack.piston:6"}, []string{"mts:mtsofficialpack.sparkplug:6", "hbm:item.piston_selenium:6"}},
		{vehItem{Kind: "Parts", Pack: "mts40k", Sys: "vildentankengine", typ: "engine_car"}, []string{"mts:mtsofficialpack.sparkplug:8", "mts:mtsofficialpack.piston:8"}, []string{"mts:mtsofficialpack.sparkplug:12", "hbm:item.piston_selenium:12"}},
		{vehItem{Kind: "Parts", Sys: "jet", typ: "engine_jet"}, []string{"mts:mtsofficialpack.sparkplug:2"}, []string{"mts:mtsofficialpack.sparkplug:2"}},
		{vehItem{Kind: "Instruments", Sys: "clock"}, []string{"mts:mtsofficialpack.plating:1", "tags:dyes/white:1"}, ntnhGauge},
		{vehItem{Kind: "Ammo", Sys: "flare"}, []string{"tags:dusts/redstone:1"}, []string{"tags:dusts/redstone:1"}},
	} {
		c.it.Common = [][]string{c.from}
		if got := c.it.ntnhified(b).Common[0]; !reflect.DeepEqual(got, c.out) {
			t.Errorf("%s: %v", c.it.Sys, got)
		}
	}
	for use, l := range ntnhFor { // every item in the lists has to exist; the built-in names have no bolts or IV items
		for k, to := range l {
			if kind, id, meta := b.lookup(to.id); to.id != "" && to.id != steelBolt && to.id != ivSpring && b.key[kind+"\t"+id+"\t"+meta] == "" {
				t.Errorf("%s, %s: there is no %s", use, k, to.id)
			}
		}
	}
}
