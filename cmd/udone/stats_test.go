package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var december = time.Date(2026, time.December, 31, 23, 0, 0, 0, time.UTC)

func TestStats_Count(t *testing.T) {
	tests := map[string]struct {
		mode    string // "" for no mode file
		before  string // the month's file before; "" for none
		command string
		ok      bool
		want    map[string]outcomes // nil: no file
	}{
		"first run":          {command: "build", ok: true, want: map[string]outcomes{"build": {OK: 1}}},
		"a failed run":       {command: "test", want: map[string]outcomes{"test": {Failed: 1}}},
		"added to the month": {before: `{"commands":{"build":{"ok":2,"failed":1},"dev":{"ok":1}}}`, command: "build", ok: true, want: map[string]outcomes{"build": {OK: 3, Failed: 1}, "dev": {OK: 1}}},
		"a corrupt file":     {before: `{"commands":`, command: "dev", ok: true, want: map[string]outcomes{"dev": {OK: 1}}},
		"mode on":            {mode: "on", command: "dev", ok: true, want: map[string]outcomes{"dev": {OK: 1}}},
		"mode off":           {mode: "off", command: "build", ok: true},
		"env is not counted": {command: "env", ok: true},
		"nor stats":          {command: "stats", ok: true},
		"nor an unknown one": {command: "install", ok: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "stats")
			if tt.mode != "" || tt.before != "" {
				require.NoError(t, os.MkdirAll(dir, 0o755))
			}
			if tt.mode != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "mode"), []byte(tt.mode+"\n"), 0o644))
			}
			if tt.before != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "2026-12.json"), []byte(tt.before), 0o644))
			}
			s := stats{dir: dir, now: december}

			counted := s.count(tt.command, tt.ok)

			assert.Equal(t, tt.want != nil, counted)
			content, err := os.ReadFile(filepath.Join(dir, "2026-12.json"))
			if tt.want == nil {
				assert.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			require.NoError(t, err)
			var got monthTotals
			require.NoError(t, json.Unmarshal(content, &got))
			assert.Equal(t, monthTotals{Month: "2026-12", Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH, Commands: tt.want}, got)
		})
	}
}

func TestStats_Count_NoDirectory(t *testing.T) {
	// Where the directory cannot be made, as under a file, the run goes
	// uncounted, and nothing fails.
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o644))
	s := stats{dir: filepath.Join(file, "stats"), now: december}

	s.count("build", true)

	assert.Empty(t, s.months())
}

func TestStats_Count_NewMonth(t *testing.T) {
	dir := t.TempDir()
	s := stats{dir: dir, now: december}
	s.count("build", true)

	s.now = december.Add(2 * time.Hour) // 2027-01-01
	s.count("dev", true)

	assert.Equal(t, []string{"2026-12", "2027-01"}, s.months())
	assert.Equal(t, []string{"2026-12"}, s.finished())
	assert.Equal(t, map[string]outcomes{"dev": {OK: 1}}, s.totals("2027-01").Commands)
}

func TestStats_Offer(t *testing.T) {
	tests := map[string]struct {
		mode        string
		interactive bool
		answer      string
		status      int
		wantSent    bool
		wantKept    bool   // December's totals are still there
		wantMode    string // afterwards
		wantOut     []string
	}{
		"ask, no terminal":       {mode: "ask", wantKept: true, wantMode: "ask"},
		"ask, yes":               {mode: "ask", interactive: true, answer: "y\n", wantSent: true, wantMode: "ask", wantOut: []string{`"build"`, "send these? [y]es / [a]lways / [n]o / ne[v]er:"}},
		"ask, always":            {mode: "ask", interactive: true, answer: "a\n", wantSent: true, wantMode: "on"},
		"ask, no":                {mode: "ask", interactive: true, answer: "n\n", wantMode: "ask"},
		"ask, never":             {mode: "ask", interactive: true, answer: "v\n", wantMode: "off"},
		"ask, no answer":         {mode: "ask", interactive: true, answer: "", wantKept: true, wantMode: "ask"},
		"ask, yes, send fails":   {mode: "ask", interactive: true, answer: "yes\n", status: http.StatusServiceUnavailable, wantKept: true, wantMode: "ask", wantOut: []string{"could not send the usage statistics of 2026-12, kept for next time"}},
		"on, without asking":     {mode: "on", wantSent: true, wantMode: "on"},
		"on, send fails":         {mode: "on", status: http.StatusInternalServerError, wantKept: true, wantMode: "on"},
		"off":                    {mode: "off", interactive: true, answer: "y\n", wantKept: true, wantMode: "off"},
		"no mode file means ask": {interactive: true, answer: "n\n", wantMode: "ask"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			bodies := make(chan []byte, 2)
			status := tt.status
			if status == 0 {
				status = http.StatusNoContent
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				if status/100 == 2 {
					bodies <- body
				}
				w.WriteHeader(status)
			}))
			defer srv.Close()
			dir := t.TempDir()
			if tt.mode != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "mode"), []byte(tt.mode+"\n"), 0o644))
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "2026-12.json"), []byte(`{"commands":{"build":{"ok":2,"failed":1}}}`), 0o644))
			var out bytes.Buffer
			s := stats{dir: dir, now: december.AddDate(0, 0, 1), interactive: tt.interactive, in: strings.NewReader(tt.answer), out: &out, url: srv.URL}

			s.offer(context.Background())

			close(bodies)
			var sent []monthTotals
			for body := range bodies {
				var got monthTotals
				require.NoError(t, json.Unmarshal(body, &got))
				sent = append(sent, got)
			}
			if tt.wantSent {
				assert.Equal(t, []monthTotals{{Month: "2026-12", Commands: map[string]outcomes{"build": {OK: 2, Failed: 1}}}}, sent)
			} else {
				assert.Empty(t, sent)
			}
			_, err := os.Stat(filepath.Join(dir, "2026-12.json"))
			assert.Equal(t, tt.wantKept, err == nil, "kept")
			assert.Equal(t, tt.wantMode, s.mode())
			for _, want := range tt.wantOut {
				assert.Contains(t, out.String(), want)
			}
			if !tt.interactive && tt.status == 0 {
				assert.Empty(t, out.String())
			}
		})
	}
}

func TestStats_Offer_ThisMonth(t *testing.T) {
	// This month's totals are not offered before it ends.
	dir := t.TempDir()
	s := stats{dir: dir, now: december, interactive: true, in: strings.NewReader("y\n"), out: io.Discard, url: "http://127.0.0.1:0"}
	s.count("build", true)

	s.offer(context.Background())

	assert.Equal(t, []string{"2026-12"}, s.months())
}

func TestNewStats_CI(t *testing.T) {
	t.Setenv("CI", "true")

	assert.False(t, newStats().interactive)
}

func TestStats_SetMode_Off(t *testing.T) {
	dir := t.TempDir()
	s := stats{dir: dir, now: december}
	s.count("build", true)

	require.NoError(t, s.setMode("off"))

	assert.Equal(t, "off", s.mode())
	assert.Empty(t, s.months(), "off deletes what was counted")
}

func TestRunStats(t *testing.T) {
	dir := t.TempDir()
	s := stats{dir: dir, now: december, url: statsURL}
	s.count("build", true)
	var out bytes.Buffer

	require.NoError(t, runStats(s, "", &out))

	assert.Contains(t, out.String(), "mode: ask")
	assert.Contains(t, out.String(), dir)
	assert.Contains(t, out.String(), "2026-12, this month, so far:")
	assert.Contains(t, out.String(), `"build": {`)
}
