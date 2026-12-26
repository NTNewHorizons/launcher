package main

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Test versions are branches, not releases, so there is no package to download. This speaks just enough of git's own
// protocol (version 2 over HTTPS) to ask GitHub for exactly the files that are missing. It needs no account, no git
// program, and does not count towards the limit of GitHub's web API.

const packGit = "https://github.com/" + packRepo + ".git/"

func pkt(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

func gitCall(ctx context.Context, cmd string, args []string) (*http.Response, error) {
	b := pkt("command="+cmd+"\n") + pkt("agent=ntnh-launcher\n") + pkt("object-format=sha1") + "0001"
	for _, x := range args {
		b += pkt(x + "\n")
	}
	return request(ctx, "POST", packGit+"git-upload-pack", map[string]string{
		"Content-Type": "application/x-git-upload-pack-request", "Accept": "application/x-git-upload-pack-result", "Git-Protocol": "version=2",
	}, []byte(b+"0000"))
}

// readPkt gives the next line; special ones (flush, delimiter) come back as nil.
func readPkt(r io.Reader) ([]byte, error) {
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n, err := strconv.ParseUint(string(h[:]), 16, 32)
	if err != nil {
		return nil, errors.New("GitHub sent something unexpected")
	}
	if n < 4 {
		return nil, nil
	}
	b := make([]byte, n-4)
	_, err = io.ReadFull(r, b)
	return b, err
}

// gitBranches lists branches under a prefix, with the commit each one is at.
func gitBranches(ctx context.Context, prefixes ...string) (map[string]string, error) {
	var args []string
	for _, p := range prefixes {
		args = append(args, "ref-prefix refs/heads/"+p)
	}
	rs, err := gitCall(ctx, "ls-refs", args)
	if err != nil {
		return nil, err
	}
	defer rs.Body.Close()
	r, out := bufio.NewReader(rs.Body), map[string]string{}
	for {
		l, err := readPkt(r)
		if err != nil {
			return nil, err
		}
		if l == nil {
			return out, nil
		}
		sha, ref, ok := strings.Cut(strings.TrimSpace(string(l)), " ")
		if name, is := strings.CutPrefix(ref, "refs/heads/"); ok && is && len(sha) == 40 {
			out[name] = sha
		}
	}
}

// bandReader takes the pack out of the lines it is wrapped in.
type bandReader struct {
	r    io.Reader
	left []byte
	add  func(int64)
}

func (b *bandReader) Read(p []byte) (int, error) {
	for len(b.left) == 0 {
		l, err := readPkt(b.r)
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return 0, err
		}
		if l == nil {
			return 0, io.EOF
		}
		if len(l) == 0 {
			continue
		}
		switch l[0] {
		case 1:
			b.left = l[1:]
			if b.add != nil {
				b.add(int64(len(l)))
			}
		case 3:
			return 0, errors.New("GitHub: " + strings.TrimSpace(string(l[1:])))
		}
	}
	n := copy(p, b.left)
	b.left = b.left[n:]
	return n, nil
}

type gitObject struct {
	kind string // commit, tree, blob
	data []byte // for a file: empty when it went to disk
	path string // where a file went
}

var gitKinds = map[byte]string{1: "commit", 2: "tree", 3: "blob", 4: "tag"}

func gitHash(kind string, size int64) interface {
	io.Writer
	Sum([]byte) []byte
} {
	h := sha1.New()
	fmt.Fprintf(h, "%s %d\x00", kind, size)
	return h
}

// gitFetch asks for objects by id. Files are written to dir under their id; everything else stays in memory.
func gitFetch(ctx context.Context, want []string, opts []string, dir string, add func(int64)) (map[string]*gitObject, error) {
	args := []string{"no-progress"}
	for _, w := range want {
		args = append(args, "want "+w)
	}
	rs, err := gitCall(ctx, "fetch", append(append(args, opts...), "done"))
	if err != nil {
		return nil, err
	}
	defer rs.Body.Close()
	r := bufio.NewReaderSize(rs.Body, 256<<10)
	for {
		l, err := readPkt(r)
		if err != nil {
			return nil, err
		}
		if s := string(l); strings.HasPrefix(s, "packfile") {
			break
		} else if strings.HasPrefix(s, "ERR ") {
			return nil, errors.New("GitHub: " + strings.TrimSpace(s[4:]))
		}
	}
	return readPack(bufio.NewReaderSize(&bandReader{r: r, add: add}, 256<<10), dir)
}

func readPack(r *bufio.Reader, dir string) (map[string]*gitObject, error) {
	bad := errors.New("the download from GitHub arrived damaged; try again")
	head := make([]byte, 12)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, err
	}
	if string(head[:4]) != "PACK" {
		return nil, bad
	}
	n := int(head[8])<<24 | int(head[9])<<16 | int(head[10])<<8 | int(head[11])
	out := map[string]*gitObject{}
	type delta struct {
		base string
		data []byte
	}
	var deltas []delta
	var z io.ReadCloser
	keep := func(kind string, b []byte) error {
		h := gitHash(kind, int64(len(b)))
		h.Write(b)
		id := hex.EncodeToString(h.Sum(nil))
		o := &gitObject{kind: kind, data: b}
		if kind == "blob" && dir != "" {
			o.data, o.path = nil, filepath.Join(dir, id)
			if err := os.WriteFile(o.path+".part", b, 0o644); err != nil {
				return err
			}
			if err := replaceFile(o.path+".part", o.path); err != nil {
				return err
			}
		}
		out[id] = o
		return nil
	}
	for i := 0; i < n; i++ {
		c, err := r.ReadByte()
		if err != nil {
			return out, err
		}
		t, size, shift := c>>4&7, int64(c&15), 4
		for c&0x80 != 0 {
			if c, err = r.ReadByte(); err != nil {
				return out, err
			}
			size |= int64(c&0x7f) << shift
			shift += 7
		}
		if size < 0 || size > 1<<30 {
			return out, bad
		}
		base := ""
		if t == 7 {
			b := make([]byte, 20)
			if _, err := io.ReadFull(r, b); err != nil {
				return out, err
			}
			base = hex.EncodeToString(b)
		} else if gitKinds[t] == "" {
			return out, bad
		}
		if z == nil {
			z, err = zlib.NewReader(r)
		} else {
			err = z.(zlib.Resetter).Reset(r, nil)
		}
		if err != nil {
			return out, err
		}
		if gitKinds[t] == "blob" && dir != "" { // straight to disk, mods are large
			tmp := filepath.Join(dir, fmt.Sprintf("in-%d.part", i))
			f, err := os.Create(tmp)
			if err != nil {
				return out, err
			}
			h := gitHash("blob", size)
			got, err := io.Copy(io.MultiWriter(f, h), z)
			if e := f.Close(); err == nil {
				err = e
			}
			if err == nil && got != size {
				err = bad
			}
			if err != nil {
				os.Remove(tmp)
				return out, err
			}
			id := hex.EncodeToString(h.Sum(nil))
			if err := replaceFile(tmp, filepath.Join(dir, id)); err != nil {
				return out, err
			}
			out[id] = &gitObject{kind: "blob", path: filepath.Join(dir, id)}
			continue
		}
		b, err := io.ReadAll(z)
		if err != nil {
			return out, err
		}
		if int64(len(b)) != size {
			return out, bad
		}
		if t == 7 {
			deltas = append(deltas, delta{base, b})
		} else if err := keep(gitKinds[t], b); err != nil {
			return out, err
		}
	}
	// Some objects come as changes to another one, which can itself be such a change.
	for len(deltas) > 0 {
		var left []delta
		for _, d := range deltas {
			o := out[d.base]
			if o == nil {
				left = append(left, d)
				continue
			}
			from := o.data
			if o.path != "" {
				var err error
				if from, err = os.ReadFile(o.path); err != nil {
					return out, err
				}
			}
			b, ok := applyDelta(from, d.data)
			if !ok {
				return out, bad
			}
			if err := keep(o.kind, b); err != nil {
				return out, err
			}
		}
		if len(left) == len(deltas) {
			return out, bad
		}
		deltas = left
	}
	return out, nil
}

func applyDelta(from, d []byte) ([]byte, bool) {
	num := func() (n int) {
		for s := 0; len(d) > 0; s += 7 {
			c := d[0]
			d = d[1:]
			n |= int(c&0x7f) << s
			if c&0x80 == 0 {
				break
			}
		}
		return
	}
	if num() != len(from) {
		return nil, false
	}
	size := num()
	if size < 0 || size > 1<<30 {
		return nil, false
	}
	out := make([]byte, 0, size)
	for len(d) > 0 {
		c := d[0]
		d = d[1:]
		if c&0x80 == 0 { // new bytes
			if c == 0 || int(c) > len(d) {
				return nil, false
			}
			out, d = append(out, d[:c]...), d[c:]
			continue
		}
		off, n := 0, 0
		for i := 0; i < 7; i++ {
			if c>>i&1 == 0 {
				continue
			}
			if len(d) == 0 {
				return nil, false
			}
			if i < 4 {
				off |= int(d[0]) << (8 * i)
			} else {
				n |= int(d[0]) << (8 * (i - 4))
			}
			d = d[1:]
		}
		if n == 0 {
			n = 0x10000
		}
		if off+n > len(from) {
			return nil, false
		}
		out = append(out, from[off:off+n]...)
	}
	return out, len(out) == size
}

type gitCommit struct {
	tree    string
	at      time.Time
	subject string
}

func parseCommit(b []byte) (c gitCommit) {
	head, msg, _ := strings.Cut(string(b), "\n\n")
	for _, l := range strings.Split(head, "\n") {
		k, v, _ := strings.Cut(l, " ")
		switch k {
		case "tree":
			c.tree = v
		case "committer":
			if f := strings.Fields(v); len(f) > 1 {
				n, _ := strconv.ParseInt(f[len(f)-2], 10, 64)
				c.at = time.Unix(n, 0)
			}
		}
	}
	c.subject, _, _ = strings.Cut(strings.TrimSpace(msg), "\n")
	return
}

// gitRoot lists the files in the top folder of a commit: name to file id.
func gitRoot(o *gitObject) map[string]string {
	out := map[string]string{}
	if o == nil || o.kind != "tree" {
		return out
	}
	for b := o.data; len(b) > 0; {
		i := bytes.IndexByte(b, 0)
		if i < 0 || len(b) < i+21 {
			break
		}
		if mode, name, _ := strings.Cut(string(b[:i]), " "); mode != "40000" && mode != "160000" {
			out[name] = hex.EncodeToString(b[i+1 : i+21])
		}
		b = b[i+21:]
	}
	return out
}

// gitFiles walks the folders of a commit: path to file id.
func gitFiles(objs map[string]*gitObject, id, prefix string, out map[string]string) error {
	o := objs[id]
	if o == nil || o.kind != "tree" {
		return errors.New("the file list from GitHub is incomplete; try again")
	}
	for b := o.data; len(b) > 0; {
		i := bytes.IndexByte(b, 0)
		if i < 0 || len(b) < i+21 {
			return errors.New("the file list from GitHub is damaged; try again")
		}
		mode, name, _ := strings.Cut(string(b[:i]), " ")
		sub := hex.EncodeToString(b[i+1 : i+21])
		b = b[i+21:]
		switch mode {
		case "40000":
			if err := gitFiles(objs, sub, prefix+name+"/", out); err != nil {
				return err
			}
		case "100644", "100755", "100664":
			out[prefix+name] = sub
		}
	}
	return nil
}
