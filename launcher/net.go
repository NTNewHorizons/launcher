package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const userAgent = "NTNH-Launcher/" + launcherVersion + " (Nuclear Tech: New Horizons)"

// rewriteURL is only replaced by test builds, to point every request at a local server.
var rewriteURL = func(u string) string { return u }

// Only test builds fill these in.
var testPort, testToken, testUI string

var client = &http.Client{
	CheckRedirect: func(rq *http.Request, via []*http.Request) error {
		if rq.URL.Scheme != "https" && via[0].URL.Scheme == "https" {
			return errors.New("it was sent on to an address that is not secure")
		}
		if len(via) >= 10 {
			return errors.New("it was sent on too many times")
		}
		return nil
	},
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConnsPerHost:   12,
		ResponseHeaderTimeout: 40 * time.Second,
		TLSHandshakeTimeout:   20 * time.Second,
		IdleConnTimeout:       60 * time.Second,
	},
}

type httpError struct {
	code int
	url  string
}

func (e *httpError) Error() string {
	h := e.url
	if u, err := url.Parse(e.url); err == nil {
		h = u.Host
	}
	switch e.code {
	case 403, 429:
		return h + " is limiting requests right now. Try again in a little while."
	case 404:
		return "Not found on " + h + "."
	}
	return fmt.Sprintf("%s answered with an error (%d).", h, e.code)
}

func request(ctx context.Context, method, u string, hdr map[string]string, body []byte) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	rq, err := http.NewRequestWithContext(ctx, method, rewriteURL(u), rd)
	if err != nil {
		return nil, err
	}
	rq.Header.Set("User-Agent", userAgent)
	for k, v := range hdr {
		rq.Header.Set(k, v)
	}
	rs, err := client.Do(rq)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) && ctx.Err() == nil {
			return nil, fmt.Errorf("could not reach %s: %v", rq.URL.Host, ue.Err)
		}
		return nil, err
	}
	if rs.StatusCode >= 400 {
		rs.Body.Close()
		return nil, &httpError{rs.StatusCode, u}
	}
	return rs, nil
}

func getBytes(ctx context.Context, u string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	rs, err := request(ctx, "GET", u, nil, nil)
	if err != nil {
		return nil, err
	}
	defer rs.Body.Close()
	b, err := io.ReadAll(io.LimitReader(rs.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("the answer from " + rs.Request.URL.Host + " was unexpectedly large")
	}
	return b, err
}

func getJSON(ctx context.Context, u string, v any) error {
	b, err := getBytes(ctx, u, 64<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// progressReader reports bytes and stalls out when nothing arrives for a while.
type progressReader struct {
	r     io.Reader
	add   func(int64)
	timer *time.Timer
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.timer.Reset(45 * time.Second)
		if p.add != nil {
			p.add(int64(n))
		}
	}
	return n, err
}

// download saves u to path (through a .part file), retrying a few times.
func download(ctx context.Context, u, path string, add func(int64)) error {
	var err error
	for try := 0; try < 4; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(try*2) * time.Second):
			}
		}
		var got int64
		err = func() error {
			c, cancel := context.WithCancel(ctx)
			defer cancel()
			rs, err := request(c, "GET", u, nil, nil)
			if err != nil {
				return err
			}
			defer rs.Body.Close()
			f, err := os.Create(path + ".part")
			if err != nil {
				return err
			}
			t := time.AfterFunc(45*time.Second, cancel)
			defer t.Stop()
			_, err = io.Copy(f, &progressReader{rs.Body, func(n int64) {
				got += n
				if add != nil {
					add(n)
				}
			}, t})
			if e := f.Close(); err == nil {
				err = e
			}
			if err != nil {
				return err
			}
			return replaceFile(path+".part", path)
		}()
		if err == nil || ctx.Err() != nil {
			return err
		}
		if add != nil {
			add(-got)
		}
		var he *httpError
		if errors.As(err, &he) && he.code == 404 {
			return err
		}
	}
	return err
}

func hostAllowed(u string) bool {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.User != nil || p.Port() != "" {
		return false
	}
	switch strings.ToLower(p.Hostname()) {
	case "github.com", "raw.githubusercontent.com", "cdn.modrinth.com", "edge.forgecdn.net", "mediafilez.forgecdn.net", "repo1.maven.org":
		return true
	}
	return false
}
