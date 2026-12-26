package main

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestNoInsecureRedirect(t *testing.T) {
	rq := func(u string) *http.Request { x, _ := url.Parse(u); return &http.Request{URL: x} }
	from := []*http.Request{rq("https://github.com/a")}
	if client.CheckRedirect(rq("http://github.com/a"), from) == nil {
		t.Error("a secure download was sent on to an insecure address")
	}
	if err := client.CheckRedirect(rq("https://objects.githubusercontent.com/a"), from); err != nil {
		t.Error(err)
	}
}

func TestHugeSetup(t *testing.T) {
	var b bytes.Buffer
	g := gzip.NewWriter(&b)
	g.Write([]byte(`{"format":1,"name":"`))
	g.Write(bytes.Repeat([]byte("a"), maxSetup))
	g.Write([]byte(`"}`))
	g.Close()
	if _, err := openSetup(b.Bytes()); err == nil {
		t.Error("opened a setup that unpacks to far too much")
	}
}

// Every address that a button in the window opens has to be on the list in main.go.
func TestLinksOnList(t *testing.T) {
	ui, _ := os.ReadFile("ui/app.js")
	src, _ := os.ReadFile("main.go")
	n := 0
	for _, x := range strings.Split(string(ui), "open('url', '")[1:] {
		u, _, _ := strings.Cut(x, "'")
		p, _ := url.Parse(u)
		if !strings.Contains(string(src), `"https://`+p.Host+`/`) {
			t.Errorf("%s would be refused", u)
		}
		n++
	}
	if n == 0 {
		t.Error("no links found")
	}
}
