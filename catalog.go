package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The firmware's smaller trust store omits GlobalSign Root R46.
//
//go:embed roots.pem
var roots []byte

func network() *http.Client {
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(roots) {
		panic("missing Bandcamp root")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	tr.TLSHandshakeTimeout = 7 * time.Second
	tr.ResponseHeaderTimeout = 8 * time.Second
	tr.MaxIdleConnsPerHost = 5
	tr.IdleConnTimeout = 45 * time.Second
	return &http.Client{Transport: tr, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 4 || !trusted(r.URL) {
			return errUnavailable
		}
		return nil
	}}
}

func trusted(u *url.URL) bool {
	h := u.Hostname()
	return u.Scheme == "https" && u.User == nil && u.Port() == "" &&
		(h == "bandcamp.com" || strings.HasSuffix(h, ".bandcamp.com") || strings.HasSuffix(h, ".bcbits.com"))
}

func (c *catalog) request(ctx context.Context, method, address string, body io.Reader, byteRange string) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil || !trusted(r.URL) {
		return nil, errUnavailable
	}
	r.Header.Set("User-Agent", "Q2-Bandcamp/1.0 (+https://github.com/DiamondBond/q2-bandcamp)")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if byteRange != "" {
		r.Header.Set("Range", byteRange)
	}
	return c.client.Do(r)
}

var (
	errUnavailable = errors.New("Unavailable on Bandcamp")
	errNetwork     = errors.New("Check Wi-Fi and try again")
	errData        = errors.New("Bandcamp didn't return this page")
	errBusy        = errors.New("Bandcamp is busy. Try again later")
)

func (c *catalog) api(ctx context.Context, path string, post any, into any) error {
	var body io.Reader
	method := "GET"
	if post != nil {
		b, err := json.Marshal(post)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
		method = "POST"
	}
	r, err := c.request(ctx, method, "https://bandcamp.com/api/"+path, body, "")
	if err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return errors.New("Check the Q2 date and Wi-Fi")
		}
		return errNetwork
	}
	defer r.Body.Close()
	switch {
	case r.StatusCode == 429 || r.StatusCode >= 500:
		return errBusy
	case r.StatusCode != 200:
		return errUnavailable
	}
	if json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(into) != nil {
		return errData
	}
	return nil
}

// Only small, stable references go through the firmware or onto the card.
// The Q2 is 32-bit and Bandcamp IDs can be larger than a signed int.
type ref struct {
	Kind     string
	Band, ID int64
}

func (k ref) String() string { return fmt.Sprintf("%s:%d:%d", k.Kind, k.Band, k.ID) }
func parseRef(s string) (ref, error) {
	p := strings.Split(s, ":")
	if len(p) != 3 {
		return ref{}, errData
	}
	b, e1 := strconv.ParseInt(p[1], 10, 64)
	id, e2 := strconv.ParseInt(p[2], 10, 64)
	k := ref{p[0], b, id}
	if e1 != nil || e2 != nil || id <= 0 || b < 0 || k.String() != s {
		return ref{}, errData
	}
	switch k.Kind {
	case "a", "t":
		if b == 0 {
			return ref{}, errData
		}
	case "b", "s":
	default:
		return ref{}, errData
	}
	return k, nil
}

type item struct {
	Key      ref
	Name, By string
	Art      int64 // negative for a photo rather than a release cover
}
type song struct {
	Release       item
	ID            int64
	Title, Artist string
	Seconds       int
	Stream        string `json:"-"`
}

func (s song) favourite() item {
	if s.Release.Key.Kind == "s" {
		return s.Release
	}
	return item{ref{"t", s.Release.Key.Band, s.ID}, s.Title, s.Artist, s.Release.Art}
}

type tag struct {
	Name     string
	Slug     string `json:"norm_name"`
	Location bool   `json:"isloc"`
}

type page struct {
	Head   item
	Link   string
	Items  []item
	Tracks []song
	Tags   []tag
	Cues   []int
	Next   string
}
type entry struct {
	data page
	at   time.Time
}
type catalog struct {
	client *http.Client
	mu     sync.Mutex
	cache  map[string]entry
}

// Keep Back and the firmware's short artwork refreshes off the network.
func (c *catalog) load(key string, fetch func() (page, error)) (page, error) {
	c.mu.Lock()
	e, ok := c.cache[key]
	c.mu.Unlock()
	if ok && time.Since(e.at) < 10*time.Minute {
		return e.data, nil
	}
	p, err := fetch()
	if err != nil {
		return page{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache == nil {
		c.cache = make(map[string]entry)
	}
	if len(c.cache) >= 24 {
		oldest := time.Now()
		var victim string
		for k, v := range c.cache {
			if v.at.Before(oldest) {
				oldest, victim = v.at, k
			}
		}
		delete(c.cache, victim)
	}
	c.cache[key] = entry{p, time.Now()}
	return p, nil
}

func (c *catalog) search(ctx context.Context, query, filter string) (page, error) {
	return c.load("search/"+filter+"/"+query, func() (page, error) {
		var body struct {
			Auto struct {
				Results []struct {
					Type, Name, Location string
					ID                   int64
					Band                 int64  `json:"band_id"`
					By                   string `json:"band_name"`
					Art                  int64  `json:"art_id"`
					Image                int64  `json:"img_id"`
				}
			}
		}
		post := map[string]any{"search_text": query, "search_filter": filter, "full_page": true, "fan_id": nil}
		if err := c.api(ctx, "bcsearch_public_api/1/autocomplete_elastic", post, &body); err != nil {
			return page{}, err
		}
		if body.Auto.Results == nil {
			return page{}, errData
		}
		var p page
		for _, r := range body.Auto.Results {
			switch r.Type {
			case "b":
				r.By, r.Art, r.Band = r.Location, -r.Image, 0
			case "a", "t":
				if r.Band <= 0 {
					continue
				}
			default:
				continue
			}
			if r.ID > 0 && r.Name != "" {
				p.Items = append(p.Items, item{ref{r.Type, r.Band, r.ID}, r.Name, r.By, r.Art})
			}
		}
		return p, nil
	})
}

func (c *catalog) discover(ctx context.Context, order, genre, cursor string) (page, error) {
	return c.load("discover/"+order+"/"+genre+"/"+cursor, func() (page, error) {
		tags := []string{}
		if genre != "" {
			tags = append(tags, genre)
		}
		post := map[string]any{"category_id": 0, "cursor": cursor, "geoname_id": 0, "include_result_types": []string{"a"},
			"size": 12, "slice": order, "tag_norm_names": tags, "time_facet_id": nil}
		var body struct {
			Results []struct {
				ItemID, BandID               int64
				Title, AlbumArtist, BandName string
				PrimaryImage                 struct{ ImageID int64 }
				PlayerData                   struct {
					ID                           int64
					Title, ArtistName, StreamURL string
					Duration                     float64
					IsStreamingDisabled          bool
				}
			}
			Cursor string
		}
		if err := c.api(ctx, "discover/1/discover_web", post, &body); err != nil {
			return page{}, err
		}
		if body.Results == nil {
			return page{}, errData
		}
		var p page
		for _, r := range body.Results {
			if r.ItemID <= 0 || r.BandID <= 0 {
				continue
			}
			i := item{ref{"a", r.BandID, r.ItemID}, r.Title, first(r.AlbumArtist, r.BandName), r.PrimaryImage.ImageID}
			p.Items = append(p.Items, i)
			t := r.PlayerData
			if t.ID > 0 && !t.IsStreamingDisabled && t.StreamURL != "" {
				p.Tracks = append(p.Tracks, song{i, t.ID, t.Title, first(t.ArtistName, i.By), int(t.Duration + 0.5), t.StreamURL})
			}
		}
		if len(p.Items) > 0 && body.Cursor != cursor && len(body.Cursor) < 160 {
			p.Next = body.Cursor
		}
		return p, nil
	})
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
func (c *catalog) open(ctx context.Context, k ref) (page, error) {
	return c.load(k.String(), func() (page, error) {
		switch k.Kind {
		case "b":
			return c.artist(ctx, k)
		case "s":
			return c.show(ctx, k)
		default:
			return c.release(ctx, k)
		}
	})
}
func (c *catalog) artist(ctx context.Context, k ref) (page, error) {
	var d struct {
		Name        string
		Image       int64 `json:"bio_image_id"`
		Discography []struct {
			ID     int64  `json:"item_id"`
			Type   string `json:"item_type"`
			Artist string `json:"artist_name"`
			Title  string
			Art    int64 `json:"art_id"`
		}
	}
	if err := c.api(ctx, fmt.Sprintf("mobile/24/band_details?band_id=%d", k.ID), nil, &d); err != nil {
		return page{}, err
	}
	if d.Name == "" {
		return page{}, errUnavailable
	}
	p := page{Head: item{k, d.Name, "Artist", -d.Image}}
	for _, r := range d.Discography {
		kind := map[string]string{"album": "a", "track": "t"}[r.Type]
		if kind != "" && r.ID > 0 {
			p.Items = append(p.Items, item{ref{kind, k.ID, r.ID}, r.Title, first(r.Artist, d.Name), r.Art})
		}
	}
	return p, nil
}

type audio struct {
	MP3 string `json:"mp3-128"`
}

func (c *catalog) release(ctx context.Context, k ref) (page, error) {
	var d struct {
		Title  string
		URL    string `json:"bandcamp_url"`
		Art    int64  `json:"art_id"`
		Artist string `json:"tralbum_artist"`
		Band   struct{ Name string }
		Tracks []struct {
			ID       int64 `json:"track_id"`
			Title    string
			Artist   string `json:"band_name"`
			Duration float64
			Stream   audio `json:"streaming_url"`
			Playable *bool `json:"is_streamable"`
		}
		Tags []tag
	}
	path := fmt.Sprintf("mobile/24/tralbum_details?band_id=%d&tralbum_id=%d&tralbum_type=%s", k.Band, k.ID, k.Kind)
	if err := c.api(ctx, path, nil, &d); err != nil {
		return page{}, err
	}
	if d.Title == "" {
		return page{}, errUnavailable
	}
	p := page{Head: item{k, d.Title, first(d.Artist, d.Band.Name), d.Art}, Link: d.URL}
	for _, t := range d.Tracks {
		if t.ID <= 0 {
			continue
		}
		if t.Playable != nil && !*t.Playable {
			t.Stream.MP3 = ""
		}
		p.Tracks = append(p.Tracks, song{p.Head, t.ID, t.Title, first(t.Artist, p.Head.By), int(t.Duration + 0.5), t.Stream.MP3})
	}
	for _, t := range d.Tags {
		if t.Name != "" && !t.Location && t.Slug != "" && len(t.Slug) < 96 {
			p.Tags = append(p.Tags, t)
		}
	}
	return p, nil
}
func (c *catalog) radio(ctx context.Context) (page, error) {
	return c.load("radio", func() (page, error) {
		var d struct {
			Results []struct {
				ID                    int64
				Title, Subtitle, Date string
				Image                 int64 `json:"image_id"`
			}
		}
		if err := c.api(ctx, "bcweekly/3/list", nil, &d); err != nil {
			return page{}, err
		}
		if len(d.Results) == 0 {
			return page{}, errData
		}
		var p page
		for _, s := range d.Results {
			date, _, _ := strings.Cut(s.Date, " 00:")
			p.Items = append(p.Items, item{ref{"s", 0, s.ID}, s.Title, join(date, s.Subtitle), -s.Image})
		}
		return p, nil
	})
}
func (c *catalog) show(ctx context.Context, k ref) (page, error) {
	var d struct {
		Title, Subtitle string
		Art             int64   `json:"show_image_id"`
		Stream          audio   `json:"audio_stream"`
		Duration        float64 `json:"audio_duration"`
		Tracks          []struct {
			Title, Artist string
			ID            int64   `json:"track_id"`
			Band          int64   `json:"band_id"`
			Album         int64   `json:"album_id"`
			Art           int64   `json:"track_art_id"`
			At            float64 `json:"timecode"`
		}
	}
	if err := c.api(ctx, fmt.Sprintf("bcweekly/3/get?id=%d", k.ID), nil, &d); err != nil {
		return page{}, err
	}
	if d.Title == "" {
		return page{}, errUnavailable
	}
	p := page{Head: item{k, d.Title, d.Subtitle, -d.Art}, Link: fmt.Sprintf("https://bandcamp.com/?show=%d", k.ID)}
	if d.Stream.MP3 != "" {
		p.Tracks = []song{{p.Head, k.ID, first(d.Subtitle, d.Title), d.Title, int(d.Duration), d.Stream.MP3}}
	}
	for _, t := range d.Tracks {
		if t.Band <= 0 || t.ID <= 0 {
			continue
		}
		r := ref{"t", t.Band, t.ID}
		if t.Album > 0 {
			r = ref{"a", t.Band, t.Album}
		}
		p.Cues = append(p.Cues, int(t.At))
		p.Items = append(p.Items, item{r, t.Title, join(duration(int(t.At)), t.Artist), t.Art})
	}
	return p, nil
}
