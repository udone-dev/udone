package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/foalk-inc/udone/internal/appenv"
	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/baseline"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMain makes the test binary stand in for udone env, which fails with
// UDONELS_TEST_ENV_STDERR on its standard error, when that is set.
func TestMain(m *testing.M) {
	if msg := os.Getenv("UDONELS_TEST_ENV_STDERR"); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestCli_Check(t *testing.T) {
	tests := map[string]struct {
		main     string
		want     string
		wantExit int
	}{
		"clean": {main: `const n: number = 1; console.log(n);`},
		"a type error": {
			main:     `const n: string = 1; console.log(n);`,
			want:     "src/main.ts:1:7: Type 'number' is not assignable to type 'string'.\n",
			wantExit: exitFound,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := apptest.App(t, map[string]string{"src/main.ts": tt.main})
			var in, out bytes.Buffer
			require.NoError(t, appenv.Write(&in, appenv.Env{App: filepath.ToSlash(app), Packages: filepath.ToSlash(t.TempDir())}))

			exit, err := cli([]string{"check", "-env", "-"}, &in, &out)

			require.NoError(t, err)
			assert.Equal(t, tt.wantExit, exit)
			assert.Equal(t, tt.want, out.String())
		})
	}
}

func TestCli_Doc(t *testing.T) {
	tree := apptest.App(t, map[string]string{
		"kit/package.json": `{"name":"kit","type":"module","exports":{".":{"types":"./index.d.ts","default":"./index.js"}}}`,
		"kit/index.d.ts": `/**
 * Adds two numbers.
 * @param a first
 */
export declare function add(a: number, b: number): number;
/** A class. */
export declare class Box {
  /** gets */
  get(): void;
}
`,
		"@jsr/qumo__moq/package.json": `{"name":"@jsr/qumo__moq","type":"module","exports":{".":{"types":"./mod.d.ts","default":"./mod.js"}}}`,
		"@jsr/qumo__moq/mod.d.ts":     "/** A track. */\nexport declare const track: string;\n",
	})
	tests := map[string]struct {
		args []string
		want string
	}{
		"a package": {
			args: []string{"kit", "add"},
			want: `function add(a: number, b: number): number
  Adds two numbers.
  @param a first
`,
		},
		"a JSR package": {
			args: []string{"@qumo/moq", "track"},
			want: "const track: string\n  A track.\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			app := apptest.App(t, map[string]string{})
			var in, out bytes.Buffer
			require.NoError(t, appenv.Write(&in, appenv.Env{
				App: filepath.ToSlash(app), Packages: filepath.ToSlash(tree),
				JSR: map[string]string{"@qumo/moq": "@jsr/qumo__moq"},
			}))

			exit, err := cli(append([]string{"doc", "-env", "-"}, tt.args...), &in, &out)

			require.NoError(t, err)
			assert.Equal(t, 0, exit)
			assert.Equal(t, tt.want, out.String())
		})
	}
}

func TestCli_Version(t *testing.T) {
	var out bytes.Buffer

	exit, err := cli([]string{"version"}, strings.NewReader(""), &out)

	require.NoError(t, err)
	assert.Equal(t, 0, exit)
	assert.Equal(t, "udonels dev\n", out.String(), "what udone compares with its own release")
}

type fakeFailingWriter struct{}

func (fakeFailingWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestCli_Version_WriteError(t *testing.T) {
	exit, err := cli([]string{"version"}, strings.NewReader(""), fakeFailingWriter{})

	assert.Equal(t, exitFailed, exit)
	assert.ErrorContains(t, err, "write failed")
}

func TestReadEnv_Stderr(t *testing.T) {
	tests := map[string]struct {
		webFeatures bool
	}{
		"with web-features":    {webFeatures: true},
		"without web-features": {webFeatures: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("UDONE", os.Args[0])
			t.Setenv("UDONELS_TEST_ENV_STDERR", "no package.json")
			var stderr bytes.Buffer

			_, err := readEnv(t.Context(), "", t.TempDir(), tt.webFeatures, strings.NewReader(""), &stderr)

			assert.ErrorContains(t, err, "udone env")
			assert.Equal(t, "no package.json\n", strings.ReplaceAll(stderr.String(), "\r\n", "\n"))
		})
	}
}

func TestCli_Failures(t *testing.T) {
	tests := map[string]struct {
		args    []string
		stdin   string
		wantErr string
	}{
		"another command":    {args: []string{"lint"}, wantErr: `"lint" is neither a command nor the app's directory`},
		"another env":        {args: []string{"check", "-env", "-"}, stdin: `{"version":99}`, wantErr: "version 99"},
		"two directories":    {args: []string{"check", "a", "b"}, wantErr: "one directory at most"},
		"an env file":        {args: []string{"check", "-env", "app.json"}, wantErr: `-env takes "-"`},
		"doc, no package":    {args: []string{"doc", "-env", "-"}, wantErr: "doc: a package and at most one symbol"},
		"doc, too many args": {args: []string{"doc", "-env", "-", "a", "b", "c"}, wantErr: "doc: a package and at most one symbol"},
		"baseline, no data":  {args: []string{"check", "-env", "-", "-baseline", "widely"}, stdin: `{"version":1,"app":"/app"}`, wantErr: "udone did not fetch web-features"},
		"runs-in, no data":   {args: []string{"check", "-env", "-", "-runs-in"}, stdin: `{"version":1,"app":"/app"}`, wantErr: "udone did not fetch web-features"},
		"a bad baseline":     {args: []string{"check", "-baseline", "wide"}, wantErr: `-baseline is widely, newly or a year, such as 2024, not "wide"`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer

			exit, err := cli(tt.args, strings.NewReader(tt.stdin), &out)

			assert.Equal(t, exitFailed, exit)
			assert.ErrorContains(t, err, tt.wantErr)
			assert.Empty(t, out.String())
		})
	}
}

func TestPrintRequirements(t *testing.T) {
	transition := baseline.Use{File: "src/main.ts", Line: 8, Col: 12, Status: baseline.Status{
		Key: "api.Document.startViewTransition", Features: []baseline.Feature{{Name: "View transitions"}},
	}}
	property := baseline.Use{By: "the tailwind plugin", Status: baseline.Status{
		Key: "css.at-rules.property", Features: []baseline.Feature{{Name: "@property"}},
	}}
	reqs := []baseline.Requirement{
		{Browser: baseline.Browser{ID: "chrome", Name: "Chrome"}, Version: "111", By: &transition},
		{Browser: baseline.Browser{ID: "safari", Name: "Safari"}, By: &transition},
		{Browser: baseline.Browser{ID: "firefox", Name: "Firefox"}, Version: "128", By: &property},
		{Browser: baseline.Browser{ID: "edge", Name: "Edge"}},
	}
	var out strings.Builder

	require.NoError(t, printRequirements(&out, reqs))

	assert.Equal(t, `Chrome   111   Document.startViewTransition (View transitions)  src/main.ts:8:12
Safari   none  Document.startViewTransition (View transitions)  src/main.ts:8:12
Firefox  128   @property                                        the tailwind plugin
Edge     any
`, out.String())
}

func TestCli_Fmt(t *testing.T) {
	app := apptest.App(t, map[string]string{
		"src/a.ts":                "const a={b:1};\n",
		"src/b.tsx":               "export const B = () => <p>b</p>;\n",
		"node_modules/x/index.js": "const x={};\n",
		"dist/a.js":               "const a={};\n",
		"src/README.md":           "not code\n",
	})
	t.Chdir(app)

	var out bytes.Buffer
	exit, err := cli([]string{"fmt", "-check"}, nil, &out)
	require.NoError(t, err)
	assert.Equal(t, exitFound, exit)
	assert.Equal(t, "src/a.ts\n", out.String())

	out.Reset()
	exit, err = cli([]string{"fmt"}, nil, &out)
	require.NoError(t, err)
	assert.Equal(t, 0, exit)
	assert.Empty(t, out.String())
	got, err := os.ReadFile(filepath.Join(app, "src", "a.ts"))
	require.NoError(t, err)
	assert.Equal(t, "const a = { b: 1 };\n", string(got))
	untouched, err := os.ReadFile(filepath.Join(app, "node_modules", "x", "index.js"))
	require.NoError(t, err)
	assert.Equal(t, "const x={};\n", string(untouched))

	exit, err = cli([]string{"fmt", "-check"}, nil, &out)
	require.NoError(t, err)
	assert.Equal(t, 0, exit)
}

func TestCli_FmtSyntaxError(t *testing.T) {
	app := apptest.App(t, map[string]string{"src/a.ts": "const = ;\n"})
	t.Chdir(app)

	exit, err := cli([]string{"fmt"}, nil, io.Discard)

	require.NoError(t, err)
	assert.Equal(t, exitFailed, exit)
	got, err := os.ReadFile(filepath.Join(app, "src", "a.ts"))
	require.NoError(t, err)
	assert.Equal(t, "const = ;\n", string(got))
}

// With -fmt, udonels check also reports each file udonels fmt would change,
// at its first changed line, and leaves a file that does not parse to the
// type errors.
func TestCli_CheckFmt(t *testing.T) {
	app := apptest.App(t, map[string]string{
		"src/main.ts":    "const n: number = 1;\nconsole.log(n,{a:1});\n",
		"src/ok.ts":      "export const ok = 1;\n",
		"src/bom.ts":     "\uFEFFexport const bom = 1;\r\n",
		"out/app.min.js": "var a=1;function b(){return a}\n", // built, outside src
	})
	var in, out bytes.Buffer
	require.NoError(t, appenv.Write(&in, appenv.Env{App: filepath.ToSlash(app), Packages: filepath.ToSlash(t.TempDir())}))

	exit, err := cli([]string{"check", "-env", "-", "-fmt"}, &in, &out)

	require.NoError(t, err)
	assert.Equal(t, exitFound, exit)
	assert.Equal(t, "src/main.ts:2:1: not formatted: udone fmt formats it\n", out.String())
}

// A file whose only difference is CRLF line endings, as git with
// core.autocrlf writes on Windows, is formatted, and udonels fmt leaves it.
func TestCli_FmtCRLF(t *testing.T) {
	app := apptest.App(t, map[string]string{"src/a.ts": "const a = 1;\r\nconsole.log(a);\r\n"})
	t.Chdir(app)

	exit, err := cli([]string{"fmt", "-check"}, nil, io.Discard)
	require.NoError(t, err)
	assert.Equal(t, 0, exit)

	exit, err = cli([]string{"fmt"}, nil, io.Discard)
	require.NoError(t, err)
	assert.Equal(t, 0, exit)
	got, err := os.ReadFile(filepath.Join(app, "src", "a.ts"))
	require.NoError(t, err)
	assert.Equal(t, "const a = 1;\r\nconsole.log(a);\r\n", string(got))
}

// udonels fmt keeps a file's byte order mark, as its editor saved it.
func TestCli_FmtKeepsBOM(t *testing.T) {
	app := apptest.App(t, map[string]string{"src/a.ts": "\uFEFFconst a={b:1};\n"})
	t.Chdir(app)

	exit, err := cli([]string{"fmt"}, nil, io.Discard)

	require.NoError(t, err)
	assert.Equal(t, 0, exit)
	got, err := os.ReadFile(filepath.Join(app, "src", "a.ts"))
	require.NoError(t, err)
	assert.Equal(t, "\uFEFFconst a = { b: 1 };\n", string(got))
}
