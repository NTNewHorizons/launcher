package main

import (
	"archive/zip"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// remoteZip reads single files out of a zip on a web server using range requests, so an
// update only downloads what changed instead of the whole 700 MB package.
type remoteZip struct {
	ctx  context.Context
	url  string
	size int64
	r    *zip.Reader

	mu     sync.Mutex
	blocks map[int64][]byte
}

const blockSize = 1 << 20

func (z *remoteZip) fetch(off, n int64) (io.ReadCloser, error) {
	rs, err := request(z.ctx, "GET", z.url, map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", off, off+n-1)}, nil)
	if err != nil {
		return nil, err
	}
	if rs.StatusCode != 206 {
		rs.Body.Close()
		return nil, errors.New("the download server does not support partial downloads")
	}
	return rs.Body, nil
}

// ReadAt serves the zip directory (cached in 1 MB blocks).
func (z *remoteZip) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		if off >= z.size {
			return n, io.EOF
		}
		bi := off / blockSize
		z.mu.Lock()
		b := z.blocks[bi]
		z.mu.Unlock()
		if b == nil {
			want := min(int64(blockSize), z.size-bi*blockSize)
			err := retry(z.ctx, 4, func() error {
				rc, err := z.fetch(bi*blockSize, want)
				if err != nil {
					return err
				}
				defer rc.Close()
				b, err = io.ReadAll(io.LimitReader(rc, want))
				if err == nil && int64(len(b)) != want {
					err = io.ErrUnexpectedEOF
				}
				return err
			})
			if err != nil {
				return n, err
			}
			z.mu.Lock()
			z.blocks[bi] = b
			z.mu.Unlock()
		}
		c := copy(p[n:], b[off-bi*blockSize:])
		n += c
		off += int64(c)
	}
	return n, nil
}

func retry(ctx context.Context, tries int, f func() error) error {
	var err error
	for i := 0; i < tries; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(i*i) * time.Second):
			}
		}
		if err = f(); err == nil || ctx.Err() != nil {
			return err
		}
	}
	return err
}

func openRemoteZip(ctx context.Context, url string, size int64) (*remoteZip, error) {
	z := &remoteZip{ctx: ctx, url: url, size: size, blocks: map[int64][]byte{}}
	r, err := zip.NewReader(z, size)
	if err != nil {
		return nil, err
	}
	z.r = r
	return z, nil
}

type wanted struct {
	f    *zip.File
	dest string
}

type span struct {
	off, end int64
	items    []wanted
	hdr      []int64
}

func headerOffsets(z *remoteZip) (map[*zip.File]int64, error) {
	// zip.File does not expose the header offset, but DataOffset would cost one request per
	// file, so the central directory is parsed here a second time for the offsets.
	tail := make([]byte, min(z.size, 65557+20))
	if _, err := z.ReadAt(tail, z.size-int64(len(tail))); err != nil && err != io.EOF {
		return nil, err
	}
	i := len(tail) - 22
	for ; i >= 0 && binary.LittleEndian.Uint32(tail[i:]) != 0x06054b50; i-- {
	}
	if i < 0 {
		return nil, zip.ErrFormat
	}
	cdSize, cdOff := int64(binary.LittleEndian.Uint32(tail[i+12:])), int64(binary.LittleEndian.Uint32(tail[i+16:]))
	if cdOff == 0xffffffff || cdSize == 0xffffffff {
		return nil, errors.New("package is too large for this launcher version")
	}
	cd := make([]byte, cdSize)
	if _, err := z.ReadAt(cd, cdOff); err != nil && err != io.EOF {
		return nil, err
	}
	res := make(map[*zip.File]int64, len(z.r.File))
	p := 0
	for _, f := range z.r.File {
		if p+46 > len(cd) || binary.LittleEndian.Uint32(cd[p:]) != 0x02014b50 {
			return nil, zip.ErrFormat
		}
		res[f] = int64(binary.LittleEndian.Uint32(cd[p+42:]))
		p += 46 + int(binary.LittleEndian.Uint16(cd[p+28:])) + int(binary.LittleEndian.Uint16(cd[p+30:])) + int(binary.LittleEndian.Uint16(cd[p+32:]))
	}
	return res, nil
}

// extract downloads the wanted files into their destinations, several ranges at a time.
func (z *remoteZip) extract(items []wanted, add func(int64)) error {
	if len(items) == 0 {
		return nil
	}
	offs, err := headerOffsets(z)
	if err != nil {
		return err
	}
	sort.Slice(items, func(i, j int) bool { return offs[items[i].f] < offs[items[j].f] })
	var spans []*span
	for _, it := range items {
		o := offs[it.f]
		e := o + 30 + int64(len(it.f.Name)) + 256 + int64(it.f.CompressedSize64)
		if n := len(spans); n > 0 && o-spans[n-1].end < 128<<10 && e-spans[n-1].off < 24<<20 {
			s := spans[n-1]
			s.end = max(s.end, e)
			s.items = append(s.items, it)
			s.hdr = append(s.hdr, o)
			continue
		}
		spans = append(spans, &span{o, e, []wanted{it}, []int64{o}})
	}
	ctx, cancel := context.WithCancel(z.ctx)
	defer cancel()
	zz := &remoteZip{ctx: ctx, url: z.url, size: z.size}
	ch := make(chan *span)
	var wg sync.WaitGroup
	var first atomic.Pointer[error]
	for w := 0; w < 6; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for s := range ch {
				if ctx.Err() != nil {
					continue
				}
				if err := zz.extractSpan(s, add); err != nil {
					first.CompareAndSwap(nil, &err)
					cancel()
				}
			}
		}()
	}
	for _, s := range spans {
		ch <- s
	}
	close(ch)
	wg.Wait()
	if e := first.Load(); e != nil {
		return *e
	}
	return z.ctx.Err()
}

func (z *remoteZip) extractSpan(s *span, add func(int64)) error {
	next := 0
	return retry(z.ctx, 5, func() error {
		ctx, cancel := context.WithCancel(z.ctx)
		defer cancel()
		zc := &remoteZip{ctx: ctx, url: z.url, size: z.size}
		pos := s.hdr[next]
		rc, err := zc.fetch(pos, min(s.end, z.size)-pos)
		if err != nil {
			return err
		}
		defer rc.Close()
		t := time.AfterFunc(45*time.Second, cancel)
		defer t.Stop()
		in := &countReader{r: &progressReader{rc, nil, t}, n: pos}
		for ; next < len(s.items); next++ {
			it := s.items[next]
			if _, err := io.CopyN(io.Discard, in, s.hdr[next]-in.n); err != nil {
				return err
			}
			var h [30]byte
			if _, err := io.ReadFull(in, h[:]); err != nil {
				return err
			}
			if binary.LittleEndian.Uint32(h[:]) != 0x04034b50 {
				return zip.ErrFormat
			}
			if _, err := io.CopyN(io.Discard, in, int64(binary.LittleEndian.Uint16(h[26:]))+int64(binary.LittleEndian.Uint16(h[28:]))); err != nil {
				return err
			}
			var got int64
			body := &addReader{io.LimitReader(in, int64(it.f.CompressedSize64)), func(n int64) { got += n; add(n) }}
			if err := writeEntry(it.f, body, it.dest); err != nil {
				add(-got)
				return err
			}
			if _, err := io.Copy(io.Discard, body); err != nil {
				return err
			}
		}
		return nil
	})
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(b []byte) (int, error) { n, e := c.r.Read(b); c.n += int64(n); return n, e }

type addReader struct {
	r   io.Reader
	add func(int64)
}

func (c *addReader) Read(b []byte) (int, error) { n, e := c.r.Read(b); c.add(int64(n)); return n, e }

func writeEntry(f *zip.File, body io.Reader, dest string) error {
	var rd io.Reader = body
	switch f.Method {
	case zip.Store:
	case zip.Deflate:
		fr := flate.NewReader(body)
		defer fr.Close()
		rd = fr
	default:
		return zip.ErrAlgorithm
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	o, err := os.Create(dest + ".part")
	if err != nil {
		return err
	}
	c := crc32.NewIEEE()
	n, err := io.Copy(io.MultiWriter(o, c), io.LimitReader(rd, int64(f.UncompressedSize64)+1))
	if e := o.Close(); err == nil {
		err = e
	}
	if err == nil && (uint64(n) != f.UncompressedSize64 || c.Sum32() != f.CRC32) {
		err = fmt.Errorf("%s arrived damaged", f.Name)
	}
	if err != nil {
		os.Remove(dest + ".part")
		return err
	}
	return replaceFile(dest+".part", dest)
}
