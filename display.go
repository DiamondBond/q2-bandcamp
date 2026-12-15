package main

import (
	"context"
	"fmt"
	"hash/fnv"
	"image"
	"image/jpeg"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

func picture(art int64, size int) string {
	if art == 0 {
		return ""
	}
	prefix := "a"
	if art < 0 {
		art = -art
		prefix = ""
	}
	return fmt.Sprintf("https://f4.bcbits.com/img/%s%010d_%d.jpg", prefix, art, size)
}

func artName(r row) string {
	h := fnv.New32a()
	io.WriteString(h, r.op+"\t"+r.arg)
	return fmt.Sprintf("%08x.jpg", h.Sum32())
}

type artwork struct {
	dir     string
	cat     *catalog
	mu      sync.Mutex
	pending map[string]bool
	failed  map[string]time.Time
	slots   chan struct{}
}

func (a *artwork) init() {
	a.pending = make(map[string]bool)
	a.failed = make(map[string]time.Time)
	a.slots = make(chan struct{}, 3)
	_ = os.MkdirAll(a.dir, 0700)
}

// A page can appear immediately. While covers are in flight Q2 Pod checks
// again in two seconds and preserves the selected row as they arrive.
func (a *artwork) start(r row) bool {
	if r.art == 0 {
		return false
	}
	path := filepath.Join(a.dir, artName(r))
	if _, err := os.Stat(path); err == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending[path] {
		return true
	}
	if time.Since(a.failed[path]) < 2*time.Minute {
		return false
	}
	if len(a.pending) >= 36 {
		return true
	}
	a.pending[path] = true
	go func() {
		a.slots <- struct{}{}
		err := a.fetch(path, r.art)
		<-a.slots
		a.mu.Lock()
		delete(a.pending, path)
		if err != nil {
			if len(a.failed) >= 128 {
				clear(a.failed)
			}
			a.failed[path] = time.Now()
		}
		a.mu.Unlock()
	}()
	return true
}

func (a *artwork) fetch(path string, id int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := a.cat.request(ctx, "GET", picture(id, 7), nil, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errData
	}
	var raw strings.Builder
	if _, err := io.Copy(&raw, io.LimitReader(res.Body, 192<<10)); err != nil {
		return err
	}
	cfg, err := jpeg.DecodeConfig(strings.NewReader(raw.String()))
	if err != nil || cfg.Width > 512 || cfg.Height > 512 {
		return errData
	}
	src, err := jpeg.Decode(strings.NewReader(raw.String()))
	if err != nil {
		return errData
	}
	side := min(cfg.Width, cfg.Height)
	const size = 120
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dst.Set(x, y, src.At((cfg.Width-side)/2+x*side/size, (cfg.Height-side)/2+y*side/size))
		}
	}
	var small strings.Builder
	if err := jpeg.Encode(&small, dst, &jpeg.Options{Quality: 85}); err != nil {
		return err
	}
	return write(path, []byte(small.String()))
}

func (a *artwork) prune() {
	files, _ := os.ReadDir(a.dir)
	if len(files) <= 160 {
		return
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".jpg") {
			continue
		}
		if info, err := f.Info(); err == nil && time.Since(info.ModTime()) > 5*time.Minute {
			os.Remove(filepath.Join(a.dir, f.Name()))
		}
	}
}

// Q2's remote row reads a QR matrix as rows of high-bit-first hex digits.
// It draws the quiet zone itself and fits a maximum of 49 modules.
func (a *app) phone(link string) bool {
	u, err := url.Parse(link)
	if err != nil || !trusted(u) || strings.HasSuffix(u.Hostname(), ".bcbits.com") {
		return false
	}
	if link == a.qr {
		return true
	}
	code, err := qrcode.New(link, qrcode.Low)
	if err != nil {
		return false
	}
	code.DisableBorder = true
	bits := code.Bitmap()
	if len(bits) > 49 {
		return false
	}
	var out strings.Builder
	fmt.Fprintf(&out, "addr=Bandcamp\nnote=Scan to open on your phone\nqrsize=%d\nqr=", len(bits))
	for _, line := range bits {
		for x := 0; x < len(line); x += 4 {
			n := 0
			for i := 0; i < 4; i++ {
				if x+i < len(line) && line[x+i] {
					n |= 8 >> i
				}
			}
			out.WriteByte("0123456789abcdef"[n])
		}
	}
	out.WriteByte('\n')
	if write(a.prefix+".state", []byte(out.String())) != nil {
		return false
	}
	a.qr = link
	return true
}
