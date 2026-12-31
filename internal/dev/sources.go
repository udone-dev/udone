package dev

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"sync/atomic"

	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/srcmap"
)

// Sources finds the app's sources in what a server of Serve serves, once
// Options.Sources names it. The zero value finds none.
type Sources struct{ server atomic.Pointer[server] }

// Stack is text, which a page at origin said, with each place it names in a
// module of the app, as origin/src/App.tsx:19:123 in a stack, as the line
// and column of the source file. A place it cannot tell stays as it is.
func (s *Sources) Stack(ctx context.Context, origin, text string) string {
	server := s.server.Load()
	if server == nil {
		return text
	}
	return server.stack(ctx, origin, text)
}

// mapper is a compiler that also gives its output with a source map (see
// srcmap): the same output, but for that.
type mapper interface {
	CompileMapped(ctx context.Context, name string, source []byte) (string, error)
}

// script is a module as the page got it. Its map is made only when a stack
// names it.
type script struct {
	sum    [sha256.Size]byte // of the code
	mapped atomic.Pointer[mapped]
}

// mapped is where a script's code comes from.
type mapped struct {
	code   string // as the page got it
	m      srcmap.Map
	before int // the bytes, all ASCII, that its first line has before what m maps
}

// line is the line of the app file at name that line and column of the
// code, counted from 1, come from, counted so too. It reports false if the
// map does not say, or says another file.
func (m *mapped) line(name string, line, column int) (int, bool) {
	if line == 1 {
		column -= m.before
	}
	source, fromLine, _, ok := m.m.Source(line, column)
	return fromLine, ok && path.Base(source) == path.Base(name)
}

// Script is the code of the module of the app the page got at name, asked
// for with query, and where its places come from: line gives, for a line
// and column of the code, counted from 1 in UTF-16 units, the line of the
// app file at name that they come from, or false. It reports false for
// what is no such script, and for one made from what the file no longer
// holds.
func (s *Sources) Script(ctx context.Context, name, query string) (code string, line func(line, column int) (int, bool), ok bool) {
	server := s.server.Load()
	if server == nil {
		return "", nil, false
	}
	made, ok := server.mappedScript(ctx, name, query)
	if !ok {
		return "", nil, false
	}
	return made.code, func(l, c int) (int, bool) { return made.line(name, l, c) }, true
}

// scriptKey is the key of the module at name, asked for with query.
func scriptKey(name, query string) string { return name + "?" + query }

// place matches a place in a script, after the page's origin.
var place = regexp.MustCompile(`/([^\s?:]+)(?:\?([^\s:)]*))?:(\d+):(\d+)`)

// stack is Sources.Stack.
func (s *server) stack(ctx context.Context, origin, text string) string {
	at := regexp.MustCompile(regexp.QuoteMeta(origin) + place.String())
	return at.ReplaceAllStringFunc(text, func(found string) string {
		m := at.FindStringSubmatch(found)
		name, err := url.PathUnescape(m[1])
		if err != nil {
			return found
		}
		line, lineErr := strconv.Atoi(m[3])
		column, columnErr := strconv.Atoi(m[4])
		if lineErr != nil || columnErr != nil {
			return found
		}
		line, column, ok := s.sourceOf(ctx, name, m[2], line, column)
		if !ok {
			return found
		}
		return fmt.Sprintf("%s/%s:%d:%d", origin, m[1], line, column)
	})
}

// sourceOf is the place in the app file at name of line and column in the
// script served at it with query. It reports false for what is no such
// script, and for one made from what the file no longer holds.
func (s *server) sourceOf(ctx context.Context, name, query string, line, column int) (fromLine, fromColumn int, ok bool) {
	made, ok := s.mappedScript(ctx, name, query)
	if !ok {
		return 0, 0, false
	}
	if line == 1 {
		column -= made.before
	}
	source, fromLine, fromColumn, ok := made.m.Source(line, column)
	return fromLine, fromColumn, ok && path.Base(source) == path.Base(name)
}

// mappedScript is where the script served at name with query comes from,
// made once. It reports false for what is no such script, and for one made
// from what the file no longer holds.
func (s *server) mappedScript(ctx context.Context, name, query string) (*mapped, bool) {
	v, ok := s.scripts.Load(scriptKey(name, query))
	if !ok {
		return nil, false
	}
	served := v.(*script) // not actionable: source stores only *script
	made := served.mapped.Load()
	if made == nil {
		var err error
		if made, err = s.mapScript(ctx, name, query, served.sum); err != nil {
			s.log.Debug("no source map", "file", name, "err", err) // not actionable: the caller goes without
			return nil, false
		}
		served.mapped.Store(made)
	}
	return made, true
}

// mapScript makes the module at name again, as source does, with its map,
// and fails if it is not the one whose sum is given.
func (s *server) mapScript(ctx context.Context, name, query string, sum [sha256.Size]byte) (*mapped, error) {
	source, err := fs.ReadFile(s.app, name)
	if err != nil {
		return nil, err
	}
	code := string(source)
	switch {
	case !importmap.Compiled(path.Ext(name)):
		code = srcmap.Attach(code, srcmap.Same(path.Base(name), code).JSON())
	case s.mapper == nil:
		return nil, errors.New("its compiler makes none")
	default:
		if code, err = s.mapper.CompileMapped(ctx, path.Base(name), source); err != nil {
			return nil, err
		}
	}
	if code, err = s.module(name, code); err != nil {
		return nil, err
	}
	code, m, err := srcmap.Detach(code)
	if err != nil {
		return nil, err
	}
	q, err := url.ParseQuery(query)
	if err != nil {
		return nil, err
	}
	before, code, err := s.finish(name, code, q)
	if err != nil {
		return nil, err
	}
	if sha256.Sum256([]byte(code)) != sum {
		return nil, errors.New("the file has changed since")
	}
	return &mapped{code: code, m: m, before: len(before)}, nil
}
