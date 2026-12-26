// Package viteenv gives the app's modules import.meta.env as Vite defines
// it: the VITE_ variables of the app's .env files and of the environment, and
// MODE, DEV, PROD, SSR and BASE_URL. udone does it for every app since 0.6.1;
// it took the vite-env plugin before.
//
// The values are written into the app's code, which anyone can read: as with
// Vite, only names that start with VITE_ get there, and they must hold no
// secret.
package viteenv

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/srcmap"
)

// Plugin is the name package.json turned it on by before 0.6.1, which only
// warns now.
const Plugin = "vite-env"

// prefix starts the names that reach the page.
const prefix = "VITE_"

var jsIdent = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)

// Env is what the app's modules get as import.meta.env.
type Env struct {
	define map[string]string // what esbuild replaces, with what
	unset  *unset            // the reads of names that have no value
}

// unset gathers, from modules read at once, the reads of names that have no
// value.
type unset struct {
	mu    sync.Mutex
	reads map[string]bool
}

// New reads the env of the app in appDir for mode, "development" or
// "production", served below base, which is BASE_URL. Its files are read in
// Vite's order, a later one winning: .env, .env.local, .env.[mode],
// .env.[mode].local. A variable of the environment wins over them all.
func New(appDir, mode, base string) (Env, error) {
	values := map[string]string{}
	for _, name := range Files(mode) {
		content, err := os.ReadFile(filepath.Join(appDir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Env{}, err
		}
		if err := parse(content, values); err != nil {
			return Env{}, fmt.Errorf("%s: %w", name, err)
		}
	}
	for _, kv := range os.Environ() {
		if name, value, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(name, prefix) {
			values[name] = value
		}
	}
	all := map[string]any{"MODE": mode, "DEV": mode != "production", "PROD": mode == "production", "SSR": false, "BASE_URL": base}
	for name, value := range values {
		if strings.HasPrefix(name, prefix) {
			all[name] = value
		}
	}
	define := map[string]string{}
	for name, value := range all {
		if !jsIdent.MatchString(name) {
			continue
		}
		literal, err := json.Marshal(value)
		if err != nil {
			return Env{}, err
		}
		define["import.meta.env."+name] = string(literal)
	}
	// A name that is not there reads as undefined, as in Vite.
	object, err := json.Marshal(all)
	if err != nil {
		return Env{}, err
	}
	define["import.meta.env"] = string(object)
	return Env{define: define, unset: &unset{reads: map[string]bool{}}}, nil
}

// Files are the names of the env files New reads for mode, in its order.
func Files(mode string) []string {
	return []string{".env", ".env.local", ".env." + mode, ".env." + mode + ".local"}
}

// parse adds the variables of a .env file to values: NAME=value lines, with
// an optional "export ", # comments, and values in single quotes, taken as
// they are, or in double quotes, where \n is a new line. ${NAME} is not
// expanded.
func parse(content []byte, values map[string]string) error {
	content = bytes.TrimPrefix(content, []byte("\uFEFF")) // as Notepad may save it
	lines := bufio.NewScanner(bytes.NewReader(content))
	for n := 1; lines.Scan(); n++ {
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" || strings.ContainsAny(name, " \t") {
			return fmt.Errorf("line %d is not NAME=value", n)
		}
		value = parseValue(strings.TrimSpace(value))
		values[name] = value
	}
	return lines.Err()
}

func parseValue(value string) string {
	if value == "" {
		return ""
	}
	if quote := value[0]; quote == '\'' || quote == '"' {
		var b strings.Builder
		for i := 1; i < len(value); i++ {
			ch := value[i]
			if quote == '"' && ch == '\\' && i+1 < len(value) {
				i++
				switch value[i] {
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				case 't':
					b.WriteByte('\t')
				case '\\', '"':
					b.WriteByte(value[i])
				default:
					b.WriteByte('\\')
					b.WriteByte(value[i])
				}
				continue
			}
			if ch == quote {
				rest := strings.TrimSpace(value[i+1:])
				if rest == "" || strings.HasPrefix(rest, "#") {
					return b.String()
				}
				break
			}
			b.WriteByte(ch)
		}
	}
	if i := strings.Index(value, " #"); i >= 0 {
		value = strings.TrimSpace(value[:i])
	}
	return value
}

// marker is what import.meta.env becomes to find out which names code reads:
// esbuild replaces the expression, not text in strings or comments.
const marker = "__udoneImportMetaEnv"

// WithoutUnset returns a copy of e that skips tracking unset env reads.
func (e Env) WithoutUnset() Env {
	e.unset = nil
	return e
}

// Module gives code, the compiled module of the app file named file, the
// env. A source map that code carries (see srcmap) is kept right.
func (e Env) Module(file, code string) (string, error) {
	if !strings.Contains(code, "import.meta.env") {
		return code, nil
	}
	if e.unset != nil {
		reads, err := marked(file, code, api.LoaderJS)
		if err != nil {
			return "", err
		}
		e.noteUnset(file, reads)
	}
	options := api.TransformOptions{
		Loader: api.LoaderJS, Format: api.FormatDefault, Charset: api.CharsetUTF8, Define: e.define,
	}
	mapped := srcmap.Attached(code)
	if mapped {
		options.Sourcemap = api.SourceMapExternal
	}
	result := api.Transform(code, options)
	if len(result.Errors) > 0 {
		return "", fmt.Errorf("%s: %s", file, result.Errors[0].Text)
	}
	if mapped {
		return srcmap.Attach(string(result.Code), result.Map), nil
	}
	return string(result.Code), nil
}

// marked is code, the app file named file read with loader, with each read
// of import.meta.env made marker.
func marked(file, code string, loader api.Loader) ([]byte, error) {
	result := api.Transform(code, api.TransformOptions{
		Loader: loader, Format: api.FormatDefault, Define: map[string]string{"import.meta.env": marker},
	})
	if len(result.Errors) > 0 {
		return nil, fmt.Errorf("%s: %s", file, result.Errors[0].Text)
	}
	return result.Code, nil
}

// readName matches a read of one name of import.meta.env, once it is marker.
var readName = regexp.MustCompile(regexp.QuoteMeta(marker) + `\.([A-Za-z_$][\w$]*)`)

// noteUnset notes the names that reads, the marked code of the app file
// named file, reads and that have no value.
func (e Env) noteUnset(file string, reads []byte) {
	e.unset.mu.Lock()
	defer e.unset.mu.Unlock()
	for _, m := range readName.FindAllSubmatch(reads, -1) {
		if name := string(m[1]); strings.HasPrefix(name, prefix) && e.define["import.meta.env."+name] == "" {
			e.unset.reads[fmt.Sprintf("%s reads import.meta.env.%s, which has no value; it is undefined in this build", file, name)] = true
		}
	}
}

// Unset tells, sorted, what the modules given the env so far read that has
// no value.
func (e Env) Unset() []string {
	if e.unset == nil {
		return nil
	}
	e.unset.mu.Lock()
	defer e.unset.mu.Unlock()
	return slices.Sorted(maps.Keys(e.unset.reads))
}
