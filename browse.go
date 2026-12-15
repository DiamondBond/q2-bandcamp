package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

func join(s ...string) string {
	var parts []string
	for _, v := range s {
		if v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " · ")
}
func duration(sec int) string {
	if sec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, (sec/60)%60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

var kinds = map[string]string{"b": "Artist", "a": "Album", "t": "Track", "s": "Show"}

func (a *app) items(r *reply, list []item) {
	for _, v := range list {
		// A radio archive can exceed a thousand entries. Only remember
		// the rows on this page, so pending hearts retain their metadata.
		if n := len(r.rows) - r.offset; n >= 0 && n < 20 {
			a.known[v.Key] = v
		}
		line := v.By
		if v.Key.Kind != "s" {
			line = join(kinds[v.Key.Kind], line)
		}
		if indexOf(a.lib.Saved, v.Key) >= 0 {
			line = join("Saved", line)
		}
		r.rows = append(r.rows, row{"list", "open", v.Name, line, v.Key.String(), "save", v.Art})
	}
}

func (a *app) pin(r *reply, i item) {
	title := "Save " + strings.ToLower(kinds[i.Key.Kind])
	if indexOf(a.lib.Saved, i.Key) >= 0 {
		title = "Remove from Saved"
	}
	r.action("save", title, "", i.Key.String())
}

func (a *app) browse(ctx context.Context, op, arg, cursor string) (reply, error) {
	var r reply
	if len(a.known) > 1024 {
		clear(a.known)
		a.rememberQueue()
	}
	if len(arg) > 350 || len(cursor) > 160 {
		return r, errData
	}
	// Each normal list can also open as Cover Flow. Re-use its exact page,
	// dropping the list's controls so every position is a real record.
	covers := op == "covers"
	if covers {
		parts := strings.SplitN(arg, "|", 3)
		if len(parts) != 3 {
			return r, errData
		}
		op, cursor, arg = parts[0], parts[1], parts[2]
		switch op {
		case "saved", "history", "open", "discover", "search", "albums", "tracks", "artists", "radio":
		default:
			return r, errData
		}
	}
	var err error
	if cursor != "" && op != "discover" {
		r.offset, err = strconv.Atoi(cursor)
		if err != nil || r.offset < 0 {
			return reply{}, errData
		}
	}
	switch op {
	case "menu":
		// A search row in first place becomes touch-only on some themes.
		r.list("discover", "Discover", "Best sellers and new releases", "top:")
		r.add("search", "", "Search", "Artists, albums and tracks", "")
		r.list("radio", "Bandcamp Radio", "Shows and tracklists", "all")
		r.list("saved", "Saved", fmt.Sprintf("%d saved · Hold Play/Pause to save", len(a.lib.Saved)), "all")
		if dir, e := os.Stat(a.musicDir()); e == nil && dir.IsDir() {
			r.list("card", "On card", "Your downloaded albums", ".")
		}
		if len(a.lib.Recent) > 0 {
			r.list("history", "Recently played", a.lib.Recent[0].Name, "all")
		}
		if len(a.lib.Searches) > 0 {
			r.list("queries", "Recent searches", a.lib.Searches[0], "")
		}
		r.action("stop", "Stop Bandcamp", "", "")
	case "card":
		err = a.onCard(&r, arg)
	case "saved", "history":
		list := a.lib.Saved
		if op == "history" {
			list = a.lib.Recent
		}
		if len(list) == 0 {
			r.info("Nothing here yet", "Hold Play/Pause on a release")
		}
		a.items(&r, list)
		if op == "history" && len(list) > 0 {
			r.action("clear", "Clear listening history", "", "history")
		}
	case "queries":
		for _, s := range a.lib.Searches {
			r.list("search", s, "", s)
		}
		if len(a.lib.Searches) > 0 {
			r.action("clear", "Clear searches", "", "searches")
		} else {
			r.info("No recent searches", "")
		}
	case "clear":
		l := a.lib
		if arg == "history" {
			l.Recent = nil
		} else if arg == "searches" {
			l.Searches = nil
		} else {
			return r, errData
		}
		err = a.save(l)
	case "search", "albums", "artists", "tracks":
		q := strings.TrimSpace(arg)
		if q == "" || len(q) > 128 {
			return r, errors.New("Enter a shorter search")
		}
		filter := map[string]string{"albums": "a", "artists": "b", "tracks": "t"}[op]
		p, e := a.cat.search(ctx, q, filter)
		if e != nil {
			return r, e
		}
		if len(p.Items) == 0 {
			r.info("No results", "Try another name")
		}
		if op == "search" {
			a.rememberQuery(q)
			n := min(5, len(p.Items))
			a.items(&r, p.Items[:n])
			r.list("tracks", "Tracks", q, q)
			r.list("albums", "Albums", q, q)
			r.list("artists", "Artists", q, q)
			p.Items = p.Items[n:]
		}
		a.items(&r, p.Items)
		r.add("search", "", "New search", "", "")
	case "styles":
		for _, genre := range []string{"All genres", "Alternative", "Ambient", "Blues", "Classical", "Country", "Electronic", "Experimental", "Folk", "Hip-hop / Rap", "Jazz", "Metal", "Pop", "Punk", "R&B / Soul", "Reggae", "Rock", "Soundtrack", "World"} {
			tag := strings.ToLower(genre)
			switch genre {
			case "All genres":
				tag = ""
			case "Hip-hop / Rap":
				tag = "hip-hop-rap"
			case "R&B / Soul":
				tag = "r-b-soul"
			}
			r.list("discover", genre, "", arg+":"+tag)
		}
	case "discover", "mix":
		order, genre, ok := strings.Cut(arg, ":")
		if !ok || (order != "new" && order != "top") {
			return r, errData
		}
		token := first(cursor, "*")
		if op == "mix" {
			genre, token, ok = strings.Cut(genre, ":")
			if !ok {
				return r, errData
			}
		}
		p, e := a.cat.discover(ctx, order, genre, token)
		if e != nil {
			return r, e
		}
		if op == "mix" {
			return r, a.start(p.Tracks, 0)
		}
		r.cursor = p.Next
		if len(p.Tracks) > 0 {
			r.action("mix", "Play mix", fmt.Sprintf("%d releases · One track each", len(p.Tracks)), arg+":"+token)
		}
		other, label := "new", "New arrivals"
		if order == "new" {
			other, label = "top", "Best sellers"
		}
		r.list("styles", "Choose genre", map[string]string{"top": "Best sellers", "new": "New arrivals"}[order], order)
		r.list("discover", label, first(genre, "All genres"), other+":"+genre)
		if len(p.Items) == 0 {
			r.info("No releases", "Try another genre")
		}
		a.items(&r, p.Items)
	case "radio":
		p, e := a.cat.radio(ctx)
		if e != nil {
			return r, e
		}
		if arg == "all" {
			r.list("radio", "Browse shows", "Pick a series", "series")
		}
		if arg == "series" {
			added := map[string]bool{}
			for _, s := range p.Items[:min(len(p.Items), 100)] {
				if !added[s.Name] && len(s.Name) < 128 {
					added[s.Name] = true
					r.list("radio", s.Name, "Latest · "+s.By, s.Name)
				}
			}
			break
		}
		var shows []item
		for _, s := range p.Items {
			if arg == "all" || s.Name == arg {
				shows = append(shows, s)
			}
		}
		if len(shows) == 0 {
			r.info("No shows available", "")
		}
		a.items(&r, shows)
	case "current":
		t, sec, ok := a.player.current()
		if !ok {
			r.info("Nothing playing", "")
			break
		}
		// The show's cue times turn the Now Playing menu into a way to
		// find the record on air without interrupting the programme.
		if t.Release.Key.Kind == "s" {
			if p, e := a.cat.open(ctx, t.Release.Key); e == nil {
				for n := len(p.Cues) - 1; n >= 0; n-- {
					if p.Cues[n] <= sec {
						a.items(&r, p.Items[n:n+1])
						r.rows[0].detail = join("On air", p.Items[n].By)
						break
					}
				}
			}
		}
		a.items(&r, []item{t.Release})
		if t.Release.Key.Kind != "s" {
			r.list("open", t.Artist, "Discography", ref{"b", 0, t.Release.Key.Band}.String())
		}
		r.list("saved", "Saved", "", "all")
	case "open", "play", "save":
		key, track, _ := strings.Cut(arg, "/")
		k, e := parseRef(key)
		if e != nil {
			return r, e
		}
		if op == "save" {
			if track != "" && track != "0" {
				id, e := strconv.ParseInt(track, 10, 64)
				if e != nil || id <= 0 {
					return r, errData
				}
				k = ref{"t", k.Band, id}
			}
			i, ok := a.known[k]
			if !ok {
				if n := indexOf(a.lib.Saved, k); n >= 0 {
					i = a.lib.Saved[n]
				} else {
					p, e := a.cat.open(ctx, k)
					if e != nil {
						return r, e
					}
					i = p.Head
				}
			}
			on := indexOf(a.lib.Saved, k) < 0
			err = a.favorite(i, on)
			if on {
				r.message = "Saved"
			} else {
				r.message = "Removed from Saved"
			}
			return r, err
		}
		p, e := a.cat.open(ctx, k)
		if e != nil {
			return r, e
		}
		a.known[k] = p.Head
		if n := indexOf(a.lib.Saved, k); n >= 0 && a.lib.Saved[n] != p.Head {
			l := a.lib
			l.Saved = append([]item(nil), l.Saved...)
			l.Saved[n] = p.Head
			_ = a.save(l)
		}
		if op == "play" {
			id, e := strconv.ParseInt(track, 10, 64)
			if e != nil {
				return r, errData
			}
			return r, a.start(p.Tracks, id)
		}
		a.details(&r, p)
	case "stop":
		return r, nil
	default:
		return r, errData
	}
	if err != nil {
		return r, err
	}
	if op != "discover" {
		offset := r.offset
		if offset > len(r.rows) {
			return reply{}, errData
		}
		r.rows = r.rows[offset:]
		if len(r.rows) > 20 {
			r.cursor = strconv.Itoa(offset + 20)
			r.rows = r.rows[:20]
		}
	}
	var records []row
	for _, v := range r.rows {
		if v.op == "open" && v.art != 0 {
			records = append(records, v)
		}
	}
	if covers {
		if len(records) == 0 {
			return reply{}, errors.New("No covers here")
		}
		r = reply{rows: records, message: "covers"}
	} else if op != "current" && a.caps["covers"] && len(records) > 1 {
		arg := op + "|" + cursor + "|" + arg
		if len(arg) < 340 {
			rowAt := 0
			for rowAt < len(r.rows) && r.rows[rowAt].op != "open" {
				rowAt++
			}
			link := row{kind: "list", op: "covers", title: "Cover Flow", arg: arg}
			r.rows = append(r.rows, row{})
			copy(r.rows[rowAt+1:], r.rows[rowAt:])
			r.rows[rowAt] = link
		}
	}
	if a.caps["art"] || covers {
		until := time.Now().Add(1800 * time.Millisecond)
		for {
			loading := false
			for _, v := range r.rows {
				if a.art.start(v) {
					loading = true
				}
			}
			if !loading {
				break
			}
			if !covers {
				r.message = "refresh"
				break
			}
			if time.Now().After(until) || ctx.Err() != nil {
				break
			}
			time.Sleep(60 * time.Millisecond)
		}
	}
	return r, nil
}

func (a *app) details(r *reply, p page) {
	i := p.Head
	key := i.Key.String()
	if i.Key.Kind == "b" {
		a.pin(r, i)
		if len(p.Items) == 0 {
			r.info("No releases", "")
		}
		a.items(r, p.Items)
		return
	}
	count, seconds := 0, 0
	for _, t := range p.Tracks {
		if t.Stream != "" {
			count++
			seconds += t.Seconds
		}
	}
	if count > 0 {
		title, by := "Play album", fmt.Sprintf("%s · %d tracks · %s", i.By, count, duration(seconds))
		if count < len(p.Tracks) {
			title = "Play available tracks"
		}
		if i.Key.Kind == "s" {
			title, by = "Play show", join(i.By, duration(seconds))
		}
		if i.Key.Kind == "t" {
			title, by = "Play track", join(i.By, duration(seconds))
		}
		r.action("play", title, by, key+"/0")
	} else {
		r.info("No public preview", i.By)
	}
	r.rows[0].art = i.Art
	r.rows[0].arg = key + "/0"
	if count > 0 {
		r.rows[0].hold = "save"
	}
	a.localAlbum(r, i)
	a.pin(r, i)
	if i.Key.Kind != "s" {
		r.list("open", i.By, "More by this artist", ref{"b", 0, i.Key.Band}.String())
	}
	if a.phone(p.Link) {
		r.add("remote", "", "Open on phone", "Scan for the Bandcamp page", "")
	}
	if i.Key.Kind == "s" {
		a.items(r, p.Items)
		return
	}
	if i.Key.Kind == "a" {
		for n, t := range p.Tracks {
			title := fmt.Sprintf("%02d  %s", n+1, t.Title)
			if t.Stream == "" {
				r.info(title, "Preview unavailable")
				continue
			}
			detail := duration(t.Seconds)
			if t.Artist != i.By {
				detail = join(t.Artist, detail)
			}
			f := t.favourite()
			a.known[f.Key] = f
			if indexOf(a.lib.Saved, f.Key) >= 0 {
				detail = join("Saved", detail)
			}
			r.action("play", title, detail, fmt.Sprintf("%s/%d", key, t.ID))
			r.rows[len(r.rows)-1].hold = "save"
		}
	}
	for _, genre := range p.Tags[:min(len(p.Tags), 3)] {
		r.list("discover", genre.Name, "More in this genre", "top:"+genre.Slug)
	}
}
func (a *app) start(tracks []song, id int64) error {
	if !a.caps["urls"] {
		return errors.New("Update Q2 Pod to stream")
	}
	if err := a.player.play(tracks, id, a.lib.Saved); err != nil {
		return errors.New("Could not start this preview")
	}
	for _, t := range tracks {
		f := t.favourite()
		a.known[f.Key] = f
		if t.Stream != "" && (id == 0 || t.ID == id) {
			a.remember(t.Release)
			id = -1
		}
	}
	return nil
}
