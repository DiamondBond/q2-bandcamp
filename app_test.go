package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(status int, s string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(s)), Header: make(http.Header)}
}
func fixture(t *testing.T, f transport) *app {
	t.Helper()
	dir := filepath.Join(t.TempDir(), ".bandcamp")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(dir, "q2-bandcamp")
	c := &catalog{client: &http.Client{Transport: f}}
	return &app{cat: c, player: &player{prefix: prefix, base: "http://127.0.0.1:18473", cat: c},
		dir: dir, prefix: prefix, known: make(map[ref]item), caps: map[string]bool{"urls": true}}
}
func ask(t *testing.T, a *app, op, arg string) reply {
	t.Helper()
	r, err := a.browse(context.Background(), op, arg, "")
	if err != nil {
		t.Fatal(op, err)
	}
	return r
}
func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestProtocol(t *testing.T) {
	f, err := parse([]byte("Q2SPOT/1\n22\tsearch\tA+B%25%09東京\n"))
	if err != nil || f[2] != "A+B%\t東京" {
		t.Fatal(f, err)
	}
	for _, s := range []string{"Q2SPOT/1\n", "Q2SPOT/1\n1\topen\t%f\n", "Q2SPOT/1\n1\topen\tx%00\n", "Q2SPOT/1\n1\topen\n2\tstop\n", "Q2SPOT/1\n1\top\t" + strings.Repeat("a", 8192) + "\n"} {
		if _, err := parse([]byte(s)); err == nil {
			t.Fatal("malformed request accepted")
		}
	}
	r := reply{}
	r.list("open", strings.Repeat("音", 120), "a\tb\nc", "x%y")
	line := strings.Split(strings.Split(r.encode("22", "ok"), "\n")[2], "\t")
	if len(line) != 6 || !utf8.ValidString(line[2]) || len(line[2]) > 255 || line[3] != "a b c" || line[4] != "x%25y" {
		t.Fatal(line)
	}
}

const record = `{"title":"Signals","bandcamp_url":"https://test.bandcamp.com/album/signals","art_id":4294967295,
"tralbum_artist":"Light","tracks":[
{"track_id":1,"title":"Locked","is_streamable":false,"streaming_url":{"mp3-128":"https://bandcamp.com/hidden"}},
{"track_id":2,"duration":102.6,"title":"Drift","streaming_url":{"mp3-128":"https://bandcamp.com/preview?private=value"}},
{"track_id":3,"title":"Focus","streaming_url":{"mp3-128":"https://bandcamp.com/next"}}],
"tags":[{"name":"Paris","isloc":true,"norm_name":"paris"},{"name":"R&B","norm_name":"r-b-soul"}]}`

func TestAlbumToQueue(t *testing.T) {
	fetches := 0
	a := fixture(t, func(r *http.Request) (*http.Response, error) {
		fetches++
		if !strings.HasSuffix(r.URL.Path, "tralbum_details") || r.URL.Query().Get("tralbum_id") != "4294967294" {
			t.Fatal(r.URL)
		}
		return response(200, record), nil
	})
	key := "a:3012345678:4294967294"
	r := ask(t, a, "open", key)
	if r.rows[0].title != "Play available tracks" || r.rows[4].kind != "info" || r.rows[5].detail != "1:43" || r.rows[7].arg != "top:r-b-soul" {
		t.Fatal(r)
	}
	state := read(t, a.prefix+".state")
	if !strings.Contains(state, "\nqrsize=") || len(state) > 1534 {
		t.Fatal(state)
	}
	ask(t, a, "save", key)
	ask(t, a, "save", r.rows[5].arg)
	if len(a.lib.Saved) != 2 || a.lib.Saved[0].Name != "Drift" {
		t.Fatal(a.lib)
	}
	ask(t, a, "play", r.rows[6].arg)
	if fetches != 1 {
		t.Fatalf("fetched album %d times", fetches)
	}
	lines := strings.Split(strings.TrimSpace(read(t, a.prefix+".urls")), "\n")
	if len(lines) != 3 || lines[0] != "#Q2URLS/1\tstart=1\tnow=1" || !strings.HasSuffix(lines[1], "\t103\tt:3012345678:2\t1") {
		t.Fatal(lines)
	}
	for _, path := range []string{a.prefix + ".urls", a.prefix + ".queue", filepath.Join(a.dir, "library.json")} {
		if strings.Contains(read(t, path), "private=value") {
			t.Fatalf("preview token in %s", path)
		}
	}
	before := read(t, a.prefix+".play")
	if _, err := a.browse(context.Background(), "play", key+"/1", ""); err == nil || read(t, a.prefix+".play") != before {
		t.Fatal("unavailable track replaced queue")
	}
	a.player.q = queue{}
	a.player.restore()
	if len(a.player.q.Songs) != 2 || a.player.q.Songs[1].Title != "Focus" {
		t.Fatal(a.player.q)
	}
	if err := write(a.prefix+".now", []byte(a.player.q.Seq+"\t1\tplaying\t4\t60\n")); err != nil {
		t.Fatal(err)
	}
	if got := ask(t, a, "current", ""); got.rows[0].title != "Signals" {
		t.Fatal(got)
	}
}

func TestRelayRefreshAndSeek(t *testing.T) {
	calls := 0
	a := fixture(t, func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.Path {
		case "/expired":
			return response(403, ""), nil
		case "/api/mobile/24/tralbum_details":
			return response(200, record), nil
		case "/preview":
			if r.Header.Get("Range") != "bytes=4-8" {
				t.Fatal(r.Header)
			}
			res := response(206, "audio")
			res.Header.Set("Content-Range", "bytes 4-8/90")
			return res, nil
		}
		t.Fatal(r.URL)
		return nil, nil
	})
	s := song{Release: item{Key: ref{"a", 1, 2}}, ID: 2, Stream: "https://bandcamp.com/expired"}
	a.player.q = queue{"22", []song{s}}
	for _, path := range []string{"/22/0.mp3", "/22/0.mp3", "/1/0.mp3", "/22/-1.mp3", "/22/https://example.com"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Range", "bytes=4-8")
		w := httptest.NewRecorder()
		a.player.ServeHTTP(w, r)
		if path == "/22/0.mp3" {
			if w.Code != 206 || w.Body.String() != "audio" || w.Header().Get("Content-Range") != "bytes 4-8/90" {
				t.Fatal(w)
			}
		} else if w.Code != 404 {
			t.Fatal(w)
		}
	}
	if calls != 4 {
		t.Fatal(calls)
	}
	for _, x := range []string{"https://bandcamp.com.evil.org", "http://bandcamp.com", "https://name@bandcamp.com", "https://bandcamp.com:8888", "https://127.0.0.1"} {
		u, _ := url.Parse(x)
		if trusted(u) {
			t.Fatal(x)
		}
	}
}

func TestSearchPagingAndCovers(t *testing.T) {
	calls := 0
	a := fixture(t, func(r *http.Request) (*http.Response, error) {
		calls++
		var results []string
		for i := 1; i <= 24; i++ {
			results = append(results, fmt.Sprintf(`{"type":"a","id":%d,"art_id":4,"name":"Album %d","band_id":3}`, i, i))
		}
		return response(200, `{"auto":{"results":[`+strings.Join(results, ",")+`]}}`), nil
	})
	a.caps["covers"] = true
	a.art.dir = t.TempDir()
	for n := 1; n <= 24; n++ {
		if err := write(filepath.Join(a.art.dir, artName(row{op: "open", arg: fmt.Sprintf("a:3:%d", n)})), []byte("cached")); err != nil {
			t.Fatal(err)
		}
	}
	r := ask(t, a, "search", "a | b")
	if r.cursor != "20" || r.rows[0].op != "covers" || len(r.rows) != 21 {
		t.Fatal(r)
	}
	covers := ask(t, a, "covers", r.rows[0].arg)
	if covers.message != "covers" || len(covers.rows) != 17 {
		t.Fatal(covers)
	}
	next, err := a.browse(context.Background(), "search", "a | b", r.cursor)
	if err != nil || next.cursor != "" || next.rows[1].title != "Album 18" || calls != 1 {
		t.Fatal(next, err, calls)
	}
	if len(a.lib.Searches) != 1 {
		t.Fatal(a.lib)
	}
	if _, e := a.browse(context.Background(), "covers", "play||a:1:2/0", ""); e == nil {
		t.Fatal("cover dispatched action")
	}
}

func TestDiscoverAndRadio(t *testing.T) {
	a := fixture(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/discover/1/discover_web":
			return response(200, `{"results":[{"itemId":11,"bandId":6,"title":"Line","bandName":"Wave","primaryImage":{"imageId":333},"playerData":{"id":91,"title":"Sea","streamUrl":"https://t4.bcbits.com/preview"}}],"cursor":"ab+c="}`), nil
		case "/api/bcweekly/3/get":
			return response(200, `{"title":"Show","subtitle":"Live","show_image_id":44,"audio_stream":{"mp3-128":"https://bandcamp.com/live"},"tracks":[{"track_id":3,"band_id":6,"timecode":0,"title":"One"},{"track_id":4,"track_art_id":73,"album_id":77,"band_id":6,"timecode":120,"title":"Two"}]}`), nil
		}
		t.Fatal(r.URL)
		return nil, nil
	})
	p := ask(t, a, "discover", "new:rock")
	if p.cursor != "ab+c=" || p.rows[0].op != "mix" {
		t.Fatal(p)
	}
	ask(t, a, "mix", p.rows[0].arg)
	if a.player.q.Songs[0].Title != "Sea" {
		t.Fatal(a.player.q)
	}
	ask(t, a, "play", "s:0:42/0")
	if err := write(a.prefix+".now", []byte(a.player.q.Seq+"\t0\tplaying\t120\t900")); err != nil {
		t.Fatal(err)
	}
	a.caps["covers"] = true
	got := ask(t, a, "current", "")
	if got.rows[0].arg != "a:6:77" || !strings.Contains(got.rows[0].detail, "On air") {
		t.Fatal(got)
	}
}

func TestHeartsAndHistory(t *testing.T) {
	a := fixture(t, nil)
	k := ref{"t", 7, 23}
	i := item{k, "Song", "Artist", 0}
	a.known[k] = i
	archive := make([]item, 1200)
	for n := range archive {
		archive[n].Key = ref{"s", 0, int64(n + 1)}
	}
	a.items(&reply{offset: 20}, archive)
	ask(t, a, "menu", "")
	if len(a.known) != 21 || a.known[k] != i {
		t.Fatal("archive evicted a pending heart")
	}
	log := filepath.Join(a.dir, "fav.log")
	if err := write(log, []byte("\nitem\t1\tt:7:23\n\nitem\t1\tt:7:23\npath\t1\t/etc/passwd\n")); err != nil {
		t.Fatal(err)
	}
	a.hearts()
	if len(a.lib.Saved) != 0 {
		t.Fatal("consumed before writer settled")
	}
	a.batch = time.Now().Add(-2 * time.Second)
	a.hearts()
	if len(a.lib.Saved) != 1 || a.lib.Saved[0] != i {
		t.Fatal(a.lib)
	}
	a.remember(i)
	a.remember(i)
	if len(a.lib.Recent) != 1 {
		t.Fatal(a.lib)
	}
	ask(t, a, "clear", "history")
	if len(a.lib.Recent) != 0 || len(a.lib.Saved) != 1 {
		t.Fatal(a.lib)
	}
	ask(t, a, "save", k.String())
	if len(a.lib.Saved) != 0 {
		t.Fatal(a.lib)
	}
}

func TestArtSize(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 180, 150)), nil); err != nil {
		t.Fatal(err)
	}
	a := fixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://f4.bcbits.com/img/a0000000777_7.jpg" {
			t.Fatal(r.URL)
		}
		return response(200, buf.String()), nil
	})
	a.art.cat = a.cat
	path := filepath.Join(a.dir, "test.jpg")
	if err := a.art.fetch(path, 777); err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(strings.NewReader(read(t, path)))
	if err != nil || img.Bounds().Dx() != 120 || img.Bounds().Dy() != 120 {
		t.Fatal(err)
	}
}

func TestPurchases(t *testing.T) {
	a := fixture(t, nil)
	dir := filepath.Join(a.musicDir(), "Light", "Signals")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"01 - Drift.FLAC", "02 - Focus.flac", "cover.jpg", ".hidden.mp3"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := ask(t, a, "card", "Light/Signals")
	if len(r.rows) != 2 || r.rows[0].op != dir+"/01 - Drift.FLAC" || r.rows[0].arg != "album" || r.rows[0].title != "01 - Drift" {
		t.Fatal(r)
	}
	var link reply
	a.localAlbum(&link, item{Key: ref{"a", 3, 4}, Name: "Signals", By: "Light"})
	if len(link.rows) != 1 || link.rows[0].kind != "local" || link.rows[0].op != dir+"/" {
		t.Fatal(link)
	}
	for _, arg := range []string{"../outside", "/etc", "Light/../../etc"} {
		if _, err := a.browse(context.Background(), "card", arg, ""); err == nil {
			t.Fatal(arg)
		}
	}
}

func TestMovedMusicDir(t *testing.T) {
	a := fixture(t, nil)
	want := a.musicDir()
	a.dir = filepath.Join(filepath.Dir(a.dir), ".q2", "apps", "bandcamp")
	if got := a.musicDir(); got != want {
		t.Fatalf("music moved from %s to %s", want, got)
	}
}
