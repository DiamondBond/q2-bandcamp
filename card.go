package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func write(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".bc-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

type library struct {
	Saved, Recent []item
	Searches      []string
}

func indexOf(list []item, key ref) int {
	for i, v := range list {
		if v.Key == key {
			return i
		}
	}
	return -1
}
func front(list []item, x item, limit int) []item {
	out := []item{x}
	for _, v := range list {
		if len(out) >= limit {
			break
		}
		if v.Key != x.Key {
			out = append(out, v)
		}
	}
	return out
}

func (a *app) save(lib library) error {
	b, err := json.Marshal(lib)
	if err != nil || write(filepath.Join(a.dir, "library.json"), b) != nil {
		return errors.New("Can't save. Check the card")
	}
	a.lib = lib
	return nil
}

func (a *app) remember(i item) {
	if indexOf(a.lib.Recent, i.Key) == 0 {
		return
	}
	l := a.lib
	l.Recent = front(l.Recent, i, 25)
	_ = a.save(l)
}

func (a *app) rememberQuery(q string) {
	l := a.lib
	if len(l.Searches) > 0 && l.Searches[0] == q {
		return
	}
	l.Searches = []string{q}
	for _, s := range a.lib.Searches {
		if !strings.EqualFold(s, q) && len(l.Searches) < 8 {
			l.Searches = append(l.Searches, s)
		}
	}
	_ = a.save(l)
}

func (a *app) favorite(i item, yes bool) error {
	l := a.lib
	n := indexOf(l.Saved, i.Key)
	if yes == (n >= 0) {
		return nil
	}
	if yes {
		if len(l.Saved) >= 500 {
			return errors.New("Saved is full. Remove one first")
		}
		l.Saved = front(l.Saved, i, 500)
	} else {
		l.Saved = append(l.Saved[:n:n], l.Saved[n+1:]...)
	}
	return a.save(l)
}

func (a *app) rememberQueue() {
	a.player.mu.RLock()
	defer a.player.mu.RUnlock()
	for _, s := range a.player.q.Songs {
		f := s.favourite()
		a.known[f.Key] = f
	}
}

// A heart can arrive after an action or while the app is stopped. Let an
// in-flight writer finish on the renamed file and replay absolute states.
func (a *app) hearts() {
	log := filepath.Join(a.dir, "fav.log")
	batch := log + ".taking"
	if _, err := os.Stat(batch); err != nil {
		if os.Rename(log, batch) != nil {
			return
		}
		a.batch = time.Now()
		return
	}
	if time.Since(a.batch) < time.Second {
		return
	}
	f, err := os.Open(batch)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Split(sc.Text(), "\t")
		if len(fields) != 3 || fields[0] != "item" || (fields[1] != "1" && fields[1] != "0") {
			continue
		}
		k, err := parseRef(fields[2])
		if err != nil {
			continue
		}
		i := a.known[k]
		if i.Name == "" {
			// The queue was lost on a reboot. Keep the link usable until the next visit to the release.
			i = item{k, "Saved track", "Open for details", 0}
			if k.Kind == "s" {
				i.Name = "Radio show"
			}
		}
		if a.favorite(i, fields[1] == "1") != nil {
			return
		}
	}
	if sc.Err() == nil {
		os.Remove(batch)
	}
}
