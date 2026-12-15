package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type app struct {
	prefix, dir string
	cat         *catalog
	player      *player
	art         artwork
	caps        map[string]bool
	stop        context.CancelFunc
	ui          sync.Mutex
	lib         library
	known       map[ref]item
	qr          string
	batch       time.Time
}

func run(ctx context.Context, dir, tmp string) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	prefix := filepath.Join(tmp, "q2-bandcamp")
	c := &catalog{client: network()}
	const addr = "127.0.0.1:18473"
	p := &player{cat: c, prefix: prefix, base: "http://" + addr}
	a := &app{dir: dir, prefix: prefix, stop: stop, player: p, cat: c, known: make(map[ref]item), caps: make(map[string]bool)}
	b, err := os.ReadFile(filepath.Join(dir, "library.json"))
	if err == nil {
		if err = json.Unmarshal(b, &a.lib); err != nil {
			return errors.New("damaged library.json")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	b, _ = os.ReadFile(filepath.Join(tmp, "q2-addon.caps"))
	for _, s := range strings.Fields(string(b)) {
		a.caps[s] = true
	}

	listener, err := net.Listen("tcp4", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	p.restore()
	a.rememberQueue()
	a.art.dir = prefix + ".art"
	a.art.cat = c
	a.art.init()
	a.hearts()
	defer os.Remove(prefix + ".state")
	socket := prefix + ".browse.sock"
	os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer l.Close()

	var active atomic.Int32
	var last atomic.Int64
	touch := func() { last.Store(time.Now().Unix()) }
	touch()
	srv := http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active.Add(1)
		defer active.Add(-1)
		defer touch()
		p.ServeHTTP(w, r)
	})}
	defer srv.Close()
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			stop()
		}
	}()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				stop()
				return
			}
			touch()
			go a.handle(ctx, conn)
		}
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var lastPlay ref
	for ticks := 0; ; ticks++ {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			if ticks%60 == 0 {
				a.art.prune()
			}
			if !a.ui.TryLock() {
				continue
			}
			a.hearts()
			if t, _, ok := p.current(); ok {
				if t.Release.Key != lastPlay {
					a.remember(t.Release)
					lastPlay = t.Release.Key
				}
				touch()
			}
			a.ui.Unlock()
			if a.caps["wake"] && active.Load() == 0 && now.Unix()-last.Load() > 300 {
				return nil
			}
		}
	}
}

func main() {
	dir := flag.String("dir", "/mnt/mmc/.bandcamp", "card app directory")
	tmp := flag.String("tmp", "/tmp", "Q2 Pod runtime directory")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := run(ctx, *dir, *tmp); err != nil {
		log.Fatal(err)
	}
}
