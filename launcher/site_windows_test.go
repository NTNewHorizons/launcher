package main

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// stands in for WebView2 and fails on any call to a place that is not expected
func TestSiteCOM(t *testing.T) {
	hs := map[int]*comHandler{}
	var went string
	got := make(chan string, 1)
	handled, cancel := 0, 0
	bad := windows.NewCallback(func(uintptr) uintptr { panic("wrong place") })
	mk := func(m map[int]uintptr) *com {
		vt := &[256]uintptr{}
		for i := range vt {
			vt[i] = bad
		}
		for i, f := range m {
			vt[i] = f
		}
		return &com{vt}
	}
	var c *com
	c = mk(map[int]uintptr{
		0:   windows.NewCallback(func(_ uintptr, g *windows.GUID, out **com) uintptr { *out = c; return 0 }),
		44:  windows.NewCallback(func(_ uintptr, h *comHandler, _ uintptr) uintptr { hs[44] = h; return 0 }),
		117: windows.NewCallback(func(_ uintptr, h *comHandler, _ uintptr) uintptr { hs[117] = h; return 0 }),
		75:  windows.NewCallback(func(_ uintptr, h *comHandler, _ uintptr) uintptr { hs[75] = h; return 0 }),
	})
	if !siteSetup(c, func(u string) { went = u }, func(u, p string) { got <- u + " " + p }) {
		t.Fatal("setup")
	}
	alloc := windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemAlloc")
	const u = "https://www.curseforge.com/x"
	text := func(v string) uintptr {
		return windows.NewCallback(func(_ uintptr, out *uintptr) uintptr {
			s, _ := windows.UTF16FromString(v)
			p, _, _ := alloc.Call(uintptr(len(s) * 2))
			copy(unsafe.Slice(*(**uint16)(unsafe.Pointer(&p)), len(s)), s)
			*out = p
			return 0
		})
	}
	args := mk(map[int]uintptr{
		3: text(u),
		6: windows.NewCallback(func(_ uintptr, v uintptr) uintptr { handled = int(v); return 0 }),
		7: windows.NewCallback(func(_ uintptr, v uintptr) uintptr { cancel = int(v); return 0 }),
		8: windows.NewCallback(func(_ uintptr, v *int32) uintptr { *v = 1; return 0 }),
	})
	for _, k := range []int{44, 117} {
		(*com)(unsafe.Pointer(hs[k])).call(3, 0, uintptr(unsafe.Pointer(args)))
	}
	if went != u || handled != 1 || cancel != 1 {
		t.Fatal(went, handled, cancel)
	}
	hidden, stopped := 0, 0
	op := mk(map[int]uintptr{2: windows.NewCallback(func(uintptr) uintptr { return 0 }), 9: text("https://cdn.modrinth.com/a.jar")})
	dl := mk(map[int]uintptr{
		3: windows.NewCallback(func(_ uintptr, out **com) uintptr { *out = op; return 0 }),
		5: windows.NewCallback(func(_ uintptr, v uintptr) uintptr { stopped = int(v); return 0 }),
		6: text(`C:\d\a.jar`),
		9: windows.NewCallback(func(_ uintptr, v uintptr) uintptr { hidden = int(v); return 0 }),
	})
	(*com)(unsafe.Pointer(hs[75])).call(3, 0, uintptr(unsafe.Pointer(dl)))
	if g := <-got; g != `https://cdn.modrinth.com/a.jar C:\d\a.jar` || hidden != 1 || stopped != 1 {
		t.Fatal(g, hidden, stopped)
	}
	if siteOwn("https://modrinth.com.evil.net/x") || !siteOwn("https://cdn.modrinth.com/data/x.jar") {
		t.Fatal("siteOwn")
	}
}
