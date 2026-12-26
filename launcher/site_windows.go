package main

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

// The parts of WebView2 that go-webview2 does not cover, called by their place in the interface.
// Numbers and ids are those of WebView2.h.

type com struct{ vt *[256]uintptr }

//go:uintptrescapes
func (c *com) call(i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(c.vt[i], append([]uintptr{uintptr(unsafe.Pointer(c))}, args...)...)
	return r
}

// as asks for a newer interface of the same object. It is nil when this WebView2 is too old for it.
func (c *com) as(id string) *com {
	g, err := windows.GUIDFromString(id)
	if err != nil {
		return nil
	}
	var out *com
	if int32(c.call(0, uintptr(unsafe.Pointer(&g)), uintptr(unsafe.Pointer(&out)))) < 0 {
		return nil
	}
	return out
}

func (c *com) text(i int) string {
	var p *uint16
	if int32(c.call(i, uintptr(unsafe.Pointer(&p)))) < 0 || p == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(p))
	return windows.UTF16PtrToString(p)
}

type comHandler struct {
	vt *[4]uintptr
	f  func(args *com)
}

var (
	comHandlers []*comHandler // WebView2 holds on to these, so they stay
	comTable    *[4]uintptr
)

func handler(f func(args *com)) uintptr {
	if comTable == nil {
		comTable = &[4]uintptr{
			windows.NewCallback(func(this, id uintptr, out *uintptr) uintptr {
				if out != nil {
					*out = 0
				}
				return 0x80004002 // E_NOINTERFACE
			}),
			windows.NewCallback(func(this uintptr) uintptr { return 1 }),
			windows.NewCallback(func(this uintptr) uintptr { return 1 }),
			windows.NewCallback(func(this *comHandler, sender uintptr, args *com) uintptr { this.f(args); return 0 }),
		}
	}
	h := &comHandler{comTable, f}
	comHandlers = append(comHandlers, h)
	return uintptr(unsafe.Pointer(h))
}

// core digs out the browser inside a window, which go-webview2 keeps to itself.
func core(w webview2.WebView) *com {
	f := reflect.ValueOf(w).Elem().FieldByName("browser")
	c, _ := reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Interface().(*edge.Chromium)
	if c == nil {
		return nil
	}
	return (*com)(unsafe.Pointer(c.GetICoreWebView2_3()))
}

func siteOwn(u string) bool {
	x, err := url.Parse(u)
	if err != nil || x.Scheme != "https" {
		return false
	}
	for _, h := range []string{"modrinth.com", "curseforge.com", "forgecdn.net"} {
		if x.Host == h || strings.HasSuffix(x.Host, "."+h) {
			return true
		}
	}
	return false
}

// siteSetup keeps the window on the two sites: no second windows, no other launcher's app, and downloads go to get.
func siteSetup(c *com, here func(string), get func(u, path string)) bool {
	token := new(int64)
	tok := uintptr(unsafe.Pointer(token))
	c.call(44, handler(func(e *com) { // NewWindowRequested
		u := e.text(3)
		byUser := new(int32)
		e.call(8, uintptr(unsafe.Pointer(byUser)))
		e.call(6, 1)
		switch {
		case siteOwn(u):
			here(u)
		case *byUser != 0 && (strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")):
			openPath(u)
		}
	}), tok)
	if x := c.as("{7a626017-28be-49b2-b865-3ba2b3522d90}"); x != nil { // ICoreWebView2_18
		x.call(117, handler(func(e *com) { e.call(7, 1) }), tok) // LaunchingExternalUriScheme: cancel
	}
	x := c.as("{20d02d59-6df2-42dc-bd06-f98a694b1302}") // ICoreWebView2_4
	if x == nil {
		return false
	}
	return int32(x.call(75, handler(func(e *com) { // DownloadStarting
		op := new(*com)
		if int32(e.call(3, uintptr(unsafe.Pointer(op)))) < 0 || *op == nil {
			return
		}
		u, path := (*op).text(9), e.text(6)
		(*op).call(2) // Release
		e.call(5, 1)  // Cancel
		e.call(9, 1)  // Handled: no download list
		go get(u, path)
	}), tok)) >= 0
}

var siteNow struct { // guarded by App.site.mu
	w webview2.WebView
	h uintptr
}

// siteWindow opens a website in the small window, or turns the open one to it.
func (a *App) siteWindow(u string) bool {
	a.win.mu.Lock()
	ok := a.win.w != nil
	a.win.mu.Unlock()
	if !ok {
		return false
	}
	a.site.mu.Lock()
	defer a.site.mu.Unlock()
	if a.site.open {
		if w := siteNow.w; w != nil {
			w.Dispatch(func() { w.Navigate(u) })
			pShowWindow.Call(siteNow.h, 9)
			pSetFore.Call(siteNow.h)
		}
		return true
	}
	a.site.open = true
	go a.siteRun(u)
	return true
}

func (a *App) siteRun(u string) {
	runtime.LockOSThread() // and never unlocked: the thread ends with the window
	defer func() {
		a.site.mu.Lock()
		a.site.open, siteNow.w, siteNow.h = false, nil, 0
		a.site.mu.Unlock()
	}()
	windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	scale := 1.0
	if d := user32.NewProc("GetDpiForSystem"); d.Find() == nil {
		if v, _, _ := d.Call(); v >= 96 {
			scale = float64(v) / 96
		}
	}
	fit := func(n int, side uintptr) uint { // no larger than the screen
		s, _, _ := user32.NewProc("GetSystemMetrics").Call(side)
		return uint(min(float64(n)*scale, float64(s)*.92))
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus:     true,
		DataPath:      filepath.Join(homeDir(), "sites"),
		WindowOptions: webview2.WindowOptions{Title: "Add mods to NTNH", Width: fit(1360, 0), Height: fit(860, 1), IconId: 2, Center: true},
	})
	if w == nil {
		logf("site: no window")
		openPath(u)
		return
	}
	h := uintptr(w.Window())
	dark := int32(1)
	pDwmAttribute.Call(h, 20, uintptr(unsafe.Pointer(&dark)), 4)
	say := func(s string) {
		b, _ := json.Marshal(s)
		w.Dispatch(func() { w.Eval("window.ntnhSay&&ntnhSay(" + string(b) + ",true)") })
	}
	c := core(w)
	if c == nil || !siteSetup(c, func(u string) { w.Navigate(u) }, func(u, path string) { a.siteGet(u, path, say) }) {
		logf("site: this WebView2 is too old to take over downloads")
	}
	w.Init(siteJS)
	a.site.mu.Lock()
	siteNow.w, siteNow.h = w, h
	a.site.mu.Unlock()
	pSetFore.Call(h)
	w.Navigate(u)
	w.Run()
}
