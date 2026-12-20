package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Keep purchased music outside the app folder. Uninstalling the app leaves
// these files in the user's collection, visible to the ordinary music scan.
func (a *app) musicDir() string {
	card := filepath.Dir(a.dir)
	if filepath.Base(card) == "apps" && filepath.Base(filepath.Dir(card)) == ".q2" {
		card = filepath.Dir(filepath.Dir(card))
	}
	return filepath.Join(card, "Bandcamp")
}

func (a *app) onCard(r *reply, folder string) error {
	root := a.musicDir()
	if folder != "." && (!filepath.IsLocal(folder) || filepath.Clean(folder) != folder || strings.HasPrefix(folder, ".")) {
		return errData
	}
	dir := filepath.Join(root, folder)
	files, err := os.ReadDir(dir)
	if err != nil {
		return errors.New("Check the Bandcamp folder on the card")
	}
	var songs []row
	for _, f := range files {
		if strings.HasPrefix(f.Name(), ".") || strings.ContainsAny(f.Name(), "\r\n\t") || f.Type()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(dir, f.Name())
		if len(path) >= 256 {
			continue
		}
		if f.IsDir() {
			r.list("card", f.Name(), "", filepath.Join(folder, f.Name()))
			continue
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".flac", ".mp3", ".wav", ".aiff", ".aif", ".m4a", ".ogg", ".opus", ".aac":
			title := strings.TrimSuffix(f.Name(), filepath.Ext(path))
			songs = append(songs, row{kind: "local", op: path, title: title, arg: "album"})
		}
	}
	r.rows = append(r.rows, songs...)
	if len(r.rows) == 0 {
		r.info("No music here", "Extract your album ZIP into this folder")
	}
	return nil
}

func (a *app) localAlbum(r *reply, i item) {
	if i.Key.Kind != "a" || !safePart(i.By) || !safePart(i.Name) {
		return
	}
	for _, dir := range []string{filepath.Join(a.musicDir(), i.By, i.Name), filepath.Join(a.musicDir(), i.By+" - "+i.Name)} {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() && len(dir)+1 < 256 {
			// A trailing slash opens Q2 Pod's album list. Without it
			// the player would try to play the directory as a single file.
			r.add("local", dir+"/", "On card", i.Name, "album")
			return
		}
	}
}
func safePart(s string) bool {
	return s != "" && !strings.HasPrefix(s, ".") && !strings.ContainsAny(s, "/\\\t\r\n")
}
