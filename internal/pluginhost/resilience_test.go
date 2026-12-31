package pluginhost

import (
	"context"
	"os"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/foalk-inc/udone/internal/browser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// kill kills the browser's processes of the type kind, "browser" or
// "renderer", as the system does one out of memory.
func kill(t *testing.T, h *Host, kind string) {
	t.Helper()
	h.mu.Lock()
	b := h.b
	h.mu.Unlock()
	var info struct {
		ProcessInfo []struct {
			Type string `json:"type"`
			ID   int    `json:"id"`
		} `json:"processInfo"`
	}
	if err := b.Call(t.Context(), "SystemInfo.getProcessInfo", nil, &info); err != nil {
		return // the browser has gone already
	}
	for _, p := range info.ProcessInfo {
		if p.Type != kind {
			continue
		}
		if proc, err := os.FindProcess(p.ID); err == nil {
			_ = proc.Kill() // not actionable: it may have ended already
		}
	}
}

// noReply calls method, which ends what would answer it, and so may get no
// reply.
func noReply(t *testing.T, call func(ctx context.Context, method string, params, result any) error, method string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_ = call(ctx, method, nil, nil) // not actionable: the reply may never come
}

func TestHost_Transform_PageDies(t *testing.T) {
	tests := map[string]struct {
		kill func(t *testing.T, h *Host, p *browser.Page)
	}{
		"page crashes": {kill: func(t *testing.T, h *Host, p *browser.Page) { noReply(t, p.Call, "Page.crash") }},
		"page closed": {kill: func(t *testing.T, h *Host, p *browser.Page) {
			h.mu.Lock()
			b := h.b
			h.mu.Unlock()
			var targets struct {
				TargetInfos []struct {
					TargetID string `json:"targetId"`
					Type     string `json:"type"`
				} `json:"targetInfos"`
			}
			require.NoError(t, b.Call(t.Context(), "Target.getTargets", nil, &targets))
			for _, target := range targets.TargetInfos {
				if target.Type == "page" {
					assert.NoError(t, b.Call(t.Context(), "Target.closeTarget", map[string]any{"targetId": target.TargetID}, nil))
				}
			}
		}},
		"renderer killed": {kill: func(t *testing.T, h *Host, p *browser.Page) { kill(t, h, "renderer") }},
		"browser crashes": {kill: func(t *testing.T, h *Host, p *browser.Page) {
			h.mu.Lock()
			b := h.b
			h.mu.Unlock()
			noReply(t, b.Call, "Browser.crash")
		}},
		"browser killed": {kill: func(t *testing.T, h *Host, p *browser.Page) { kill(t, h, "browser") }},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := startHost(t, Options{Plugins: []string{"testdata/slow"}})
			pg := <-h.idle
			p := pg.p // the only page, which the transform below takes
			h.idle <- pg
			type result struct {
				code string
				err  error
			}
			done := make(chan result, 1)
			go func() {
				got, err := h.Transform(t.Context(), "dev", "wait.slow", "code")
				done <- result{got.Code, err}
			}()
			require.Eventually(t, func() bool {
				var waiting bool
				return p.Eval(t.Context(), "globalThis.waiting === true", &waiting) == nil && waiting
			}, 10*time.Second, 10*time.Millisecond, "the hook did not start")

			tt.kill(t, h, p)

			select {
			case r := <-done:
				require.NoError(t, r.err)
				assert.Equal(t, "code wait.slow", r.code, "the hook ran again in a new page")
			case <-time.After(time.Minute):
				t.Fatal("the transform did not end")
			}
			got, err := h.Transform(t.Context(), "dev", "a.slow", "code")
			require.NoError(t, err)
			assert.Equal(t, "code a.slow", got.Code)
		})
	}
}

func TestHost_Transform_Timeout(t *testing.T) {
	h := startHost(t, Options{Plugins: []string{"testdata/slow"}, Timeout: 500 * time.Millisecond})
	started := time.Now()
	_, err := h.Transform(t.Context(), "dev", "hang.slow", "code")
	assert.ErrorIs(t, err, errTimeout)
	assert.ErrorContains(t, err, "plugin slow: hang.slow: the transform did not finish in 500ms")
	assert.Less(t, time.Since(started), 10*time.Second)

	got, err := h.Transform(t.Context(), "dev", "a.slow", "code")
	require.NoError(t, err, "a new page took the hung one's place")
	assert.Equal(t, "code a.slow", got.Code)
}

func TestHost_Transform_DiesTwice(t *testing.T) {
	h := startHost(t, Options{Plugins: []string{"testdata/slow"}})
	killing, stop := context.WithCancel(t.Context())
	killed := make(chan struct{})
	go func() { // every page, as soon as it opens
		defer close(killed)
		for killing.Err() == nil {
			kill(t, h, "renderer")
			time.Sleep(20 * time.Millisecond)
		}
	}()
	started := time.Now()
	_, err := h.Transform(t.Context(), "dev", "wait.slow", "code")
	stop()
	<-killed
	assert.Error(t, err)
	assert.ErrorContains(t, err, "plugin slow: wait.slow: ")
	assert.Less(t, time.Since(started), time.Minute)

	got, err := h.Transform(t.Context(), "dev", "a.slow", "code")
	require.NoError(t, err, "the page opened again once nothing killed it")
	assert.Equal(t, "code a.slow", got.Code)
}

func TestHost_Close(t *testing.T) {
	before := runtime.NumGoroutine()
	h := startHost(t, Options{Plugins: []string{"testdata/slow"}, Pages: 2, Timeout: 500 * time.Millisecond})
	_, err := h.Transform(t.Context(), "dev", "hang.slow", "code")
	require.ErrorIs(t, err, errTimeout)
	kill(t, h, "browser")
	_, err = h.Transform(t.Context(), "dev", "a.slow", "code")
	require.NoError(t, err)
	running := make(chan error, 1)
	go func() { // when the host closes
		_, err := h.Transform(t.Context(), "dev", "wait.slow", "code")
		running <- err
	}()

	require.NoError(t, h.Close())
	select {
	case err := <-running:
		if err != nil { // unless it ended first
			assert.ErrorIs(t, err, errHostClosed)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("a transform still ran after Close")
	}
	// Polled here, not with assert.Eventually, which counts its own.
	left := runtime.NumGoroutine()
	for deadline := time.Now().Add(10 * time.Second); left > before && time.Now().Before(deadline); left = runtime.NumGoroutine() {
		time.Sleep(50 * time.Millisecond)
	}
	if !assert.LessOrEqual(t, left, before, "goroutines left after Close") {
		var sb strings.Builder
		_ = pprof.Lookup("goroutine").WriteTo(&sb, 1) // not actionable: only for the log
		t.Log(sb.String())
	}
}
