package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The firmware owns playback. Keep its queue usable across seeks, a USB
// disconnect, or the expiry of a preview URL by resolving each track here.
type queue struct {
	Seq   string
	Songs []song
}
type player struct {
	prefix, base string
	cat          *catalog
	mu           sync.RWMutex
	q            queue
}

func (p *player) restore() {
	var q queue
	if b, err := os.ReadFile(p.prefix + ".queue"); err == nil && json.Unmarshal(b, &q) == nil {
		p.q = q
	}
}

func (p *player) play(tracks []song, start int64, saved []item) error {
	q := queue{Seq: strconv.FormatInt(time.Now().UnixNano(), 10)}
	pos := -1
	for _, t := range tracks {
		if t.Stream == "" {
			continue
		}
		if pos < 0 && (t.ID == start || start == 0) {
			pos = len(q.Songs)
		}
		q.Songs = append(q.Songs, t)
	}
	if pos < 0 {
		return errors.New("No preview available")
	}
	var buf strings.Builder
	fmt.Fprintf(&buf, "#Q2URLS/1\tstart=%d\tnow=1\n", pos)
	for n, t := range q.Songs {
		path := fmt.Sprintf("%s/%s/%d", p.base, q.Seq, n)
		art := ""
		if t.Release.Art != 0 {
			art = path + ".jpg"
		}
		fav := t.favourite().Key
		on := 0
		if indexOf(saved, fav) >= 0 {
			on = 1
		}
		fmt.Fprintf(&buf, "%s.mp3\t%s\t%s\t%s\t%s\t%d\t%s\t%d\n", path, clean(t.Title), clean(t.Artist), clean(t.Release.Name), art, t.Seconds, fav, on)
	}
	if buf.Len() > 256<<10 {
		return errors.New("Queue too long")
	}
	b, err := json.Marshal(q)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// .play is the commit point for Q2 Pod. The seq changes even on replay.
	if err := write(p.prefix+".queue", b); err != nil {
		return err
	}
	if err := write(p.prefix+".urls", []byte(buf.String())); err != nil {
		return err
	}
	if err := write(p.prefix+".play", []byte(q.Seq+" "+p.prefix+".urls\n")); err != nil {
		return err
	}
	p.q = q
	return nil
}

func (p *player) lookup(seq string, n int) (song, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if seq != p.q.Seq || n < 0 || n >= len(p.q.Songs) {
		return song{}, false
	}
	return p.q.Songs[n], true
}

func (p *player) current() (song, int, bool) {
	b, _ := os.ReadFile(p.prefix + ".now")
	fields := strings.Fields(string(b))
	if len(fields) != 5 || fields[2] == "stopped" {
		return song{}, 0, false
	}
	n, err := strconv.Atoi(fields[1])
	if err != nil {
		return song{}, 0, false
	}
	t, ok := p.lookup(fields[0], n)
	sec, _ := strconv.Atoi(fields[3])
	return t, sec, ok
}

func (p *player) refresh(ctx context.Context, t song) string {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	k := t.Release.Key
	p.cat.mu.Lock()
	delete(p.cat.cache, k.String())
	p.cat.mu.Unlock()
	d, err := p.cat.open(ctx, k)
	if err == nil {
		for _, s := range d.Tracks {
			if s.ID == t.ID {
				return s.Stream
			}
		}
	}
	return ""
}

// Serve only entries of the active queue on loopback. Never take a remote
// address from the request. Forward Range for the stock player's scrubber.
func (p *player) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	seq, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	index, ext, _ := strings.Cut(file, ".")
	n, err := strconv.Atoi(index)
	t, ok := p.lookup(seq, n)
	if err != nil || !ok || (ext != "jpg" && ext != "mp3") || (r.Method != "GET" && r.Method != "HEAD") {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Hour)
	defer cancel()
	address := t.Stream
	if ext == "jpg" {
		address = picture(t.Release.Art, 10)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if address == "" && ext == "mp3" {
			address = p.refresh(ctx, t)
			p.mu.Lock()
			if p.q.Seq == seq {
				p.q.Songs[n].Stream = address
			}
			p.mu.Unlock()
		}
		if address == "" {
			break
		}
		resp, err := p.cat.request(ctx, r.Method, address, nil, r.Header.Get("Range"))
		if err != nil {
			break
		}
		if ext == "mp3" && attempt == 0 && (resp.StatusCode == 403 || resp.StatusCode == 404 || resp.StatusCode == 410) {
			resp.Body.Close()
			address = ""
			continue
		}
		defer resp.Body.Close()
		for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified"} {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		if r.Method == "GET" {
			_, _ = io.Copy(w, resp.Body)
		}
		return
	}
	http.Error(w, "Preview unavailable", http.StatusBadGateway)
}
