package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type row struct {
	kind, op, title, detail, arg, hold string
	art                                int64
}
type reply struct {
	offset          int
	rows            []row
	message, cursor string
}

func (r *reply) add(kind, op, title, detail, arg string) {
	r.rows = append(r.rows, row{kind: kind, op: op, title: title, detail: detail, arg: arg})
}
func (r *reply) list(op, title, detail, arg string)   { r.add("list", op, title, detail, arg) }
func (r *reply) action(op, title, detail, arg string) { r.add("action", op, title, detail, arg) }
func (r *reply) info(title, detail string)            { r.add("info", "", title, detail, "") }

func clean(s string) string {
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, "\x00", "")), " ")
	if len(s) <= 255 {
		return s
	}
	n := 252
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

var escape = strings.NewReplacer("%", "%25", "\t", "%09", "\n", "%0A", "\r", "%0D")

func (r reply) encode(id, status string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Q2SPOT/1\n%s\t%s\t%s\t%s\n", id, status, escape.Replace(r.message), escape.Replace(r.cursor))
	for _, v := range r.rows {
		line := []string{v.kind, v.op, clean(v.title), clean(v.detail), v.arg, v.hold}
		for i, s := range line {
			line[i] = escape.Replace(s)
		}
		b.WriteString(strings.Join(line, "\t") + "\n")
	}
	if len(r.rows) > 50 || b.Len() > 65536 {
		return reply{message: "Page too long"}.encode(id, "error")
	}
	return b.String()
}
func parse(b []byte) ([]string, error) {
	const header = "Q2SPOT/1\n"
	s := string(b)
	if len(s) <= len(header) || len(s) > 8192 || !strings.HasPrefix(s, header) || !strings.HasSuffix(s, "\n") || !utf8.ValidString(s) {
		return nil, errData
	}
	s = s[len(header) : len(s)-1]
	if strings.ContainsAny(s, "\r\n\x00") {
		return nil, errData
	}
	fields := strings.Split(s, "\t")
	if len(fields) < 2 || len(fields) > 4 {
		return nil, errData
	}
	if _, err := strconv.ParseUint(fields[0], 10, 32); err != nil {
		return nil, errData
	}
	for i := 1; i < len(fields); i++ {
		v, err := url.PathUnescape(fields[i])
		if err != nil || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return nil, errData
		}
		fields[i] = v
	}
	return fields, nil
}
func (a *app) handle(ctx context.Context, c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(14 * time.Second))
	b, err := io.ReadAll(io.LimitReader(c, 8193))
	if err != nil {
		return
	}
	f, err := parse(b)
	if err != nil {
		return
	}
	id, op := f[0], f[1]
	args := append(f[2:], "", "")
	ctx, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()
	a.ui.Lock()
	defer a.ui.Unlock()
	if ctx.Err() != nil {
		return
	}
	r, err := a.browse(ctx, op, args[0], args[1])
	status := "ok"
	if err != nil {
		status = "error"
		r = reply{message: err.Error()}
	}
	io.WriteString(c, r.encode(id, status))
	if op == "stop" {
		a.stop()
	}
}
