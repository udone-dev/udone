package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/foalk-inc/udone/internal/appenv"
	"github.com/foalk-inc/udone/internal/check"
	"github.com/foalk-inc/udone/internal/dev"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMain lets the test binary stand in for udonels: with
// UDONE_TEST_UDONELS_EXIT set, it prints a line to each output and exits with
// that status, as udonels check does. With UDONE_TEST_UDONELS_CHECK set, it
// checks the app, as udonels check -env - does.
func TestMain(m *testing.M) {
	if os.Getenv("UDONE_TEST_UDONELS_CHECK") != "" {
		found, err := checkApp(os.Stdin, os.Stdout)
		if err != nil {
			panic(err) // status 2
		}
		if found {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if status := os.Getenv("UDONE_TEST_UDONELS_EXIT"); status != "" {
		code, err := strconv.Atoi(status)
		if err != nil {
			panic(err)
		}
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			panic(err)
		}
		if _, err := fmt.Println("src/main.ts:1:1: x"); err != nil {
			panic(err)
		}
		if slices.Contains(os.Args, "-runs-in") {
			if _, err := fmt.Println("Runs in Chrome 1"); err != nil {
				panic(err)
			}
		}
		if _, err := fmt.Fprintln(os.Stderr, "why it failed"); err != nil {
			panic(err)
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// checkApp writes the type errors of the app that env, appenv's JSON,
// describes to w, and says whether it has any.
func checkApp(env io.Reader, w io.Writer) (found bool, err error) {
	app, err := appenv.Read(env)
	if err != nil {
		return false, err
	}
	result, err := check.Check(context.Background(), check.Config{
		AppDir: app.App, PkgDir: app.Packages, JSXImportSource: app.JSXImportSource, Locals: app.Locals, Plugins: app.Plugins, JSR: app.JSR,
	})
	if err != nil {
		return false, err
	}
	for _, line := range result.Errors {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return false, err
		}
	}
	return len(result.Errors) > 0, nil
}

func TestRunUdonels(t *testing.T) {
	tests := map[string]struct {
		status    int
		wantFound bool
		wantErr   string
	}{
		"nothing found":         {status: 0},
		"something to fix":      {status: 1, wantFound: true},
		"failed, and said why":  {status: 2, wantErr: errUdonelsFailed.Error()},
		"failed some other way": {status: 3, wantErr: "udonels: exit status 3"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("UDONE_TEST_UDONELS_EXIT", strconv.Itoa(tt.status))

			found, err := runUdonels(t.Context(), os.Args[0], appenv.Env{App: "/app"}, nil, io.Discard, io.Discard)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantFound, found)
		})
	}
}

// A check that ends because udone stops is neither a finding nor a failure
// of udonels, whatever status it ends with.
func TestRunUdonels_Stopped(t *testing.T) {
	t.Setenv("UDONE_TEST_UDONELS_EXIT", "1")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	found, err := runUdonels(ctx, os.Args[0], appenv.Env{App: "/app"}, nil, io.Discard, io.Discard)

	assert.ErrorIs(t, err, context.Canceled)
	assert.False(t, found)
}

func TestDevCheck(t *testing.T) {
	tests := map[string]struct {
		status   string
		features string // env's web-features
		want     dev.Checked
		wantErr  string
	}{
		"its lines": {status: "1", want: dev.Checked{Errors: []string{"src/main.ts:1:1: x"}}},
		"with web-features, the browsers last": {
			status: "1", features: "/cache/data.json",
			want: dev.Checked{Errors: []string{"src/main.ts:1:1: x"}, Browsers: "Runs in Chrome 1"},
		},
		"its reason, as error": {status: "2", wantErr: "why it failed"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("UDONE_TEST_UDONELS_EXIT", tt.status)

			got, err := devCheck(t.Context(), os.Args[0], appenv.Env{App: "/app", WebFeatures: tt.features})

			if tt.wantErr != "" {
				assert.Equal(t, tt.wantErr, strings.TrimSpace(err.Error()))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestUdonels_Named(t *testing.T) {
	t.Setenv("UDONELS", "/opt/udonels")

	got, err := udonels(t.Context(), t.TempDir())

	require.NoError(t, err)
	assert.Equal(t, "/opt/udonels", got)
}
