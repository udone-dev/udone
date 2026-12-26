//go:build js && wasm

// Command udone-dev-wasm is udone dev for a browser's Web Worker; see
// README.md.
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"syscall/js"

	"github.com/foalk-inc/udone/internal/dev"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/jsx"
	"github.com/foalk-inc/udone/internal/npm"
)

// app is where worker.js has the app's files.
const app = "/app"

func main() {
	host := js.Global().Get("udoneHost")
	if err := serve(context.Background(), host); err != nil {
		host.Call("failed", err.Error())
	}
}

func serve(ctx context.Context, host js.Value) error {
	manifest, err := os.ReadFile(app + "/package.json")
	if err != nil {
		return err
	}
	declared, err := npm.ParseManifest(manifest)
	if err != nil {
		return err
	}
	if slices.Contains(declared.Udone.Plugins, "tailwind") {
		return errors.New("the tailwind plugin runs a program, which a browser cannot")
	}
	lock, err := os.ReadFile(app + "/js.lock")
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelWarn}))
	packages, lock, err := npm.NewClient(npm.Public, 0, log).Resolve(ctx, declared.Reqs(), lock, true)
	if err != nil {
		return err
	}
	compiler, err := compilerFor(declared, host)
	if err != nil {
		return err
	}
	// Go has a network of its own here, within the program.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	get := getter(ln.Addr())
	go func() {
		// Answered once Serve has read the app; if it cannot, main tells why.
		if _, _, err := get(ctx, "/@udone/client", ""); err == nil {
			host.Call("ready", js.FuncOf(func(_ js.Value, args []js.Value) any {
				go answer(ctx, get, args[0].String(), args[1].String(), args[2])
				return nil
			}))
		}
	}()
	return dev.Serve(ctx, ln, dev.Options{
		Compiler: compiler, Production: noPackages{}, Fetcher: noPackages{}, AppDir: app,
		CacheDir: "/cache", // which is not there, nor needed but to make a record
		LockID:   importmap.LockID(lock), Packages: packages, Declared: declared,
		CDN: "https://cdn.jsdelivr.net/npm/", Log: log, Out: os.Stdout,
		Updates: func(message []byte) { host.Call("update", string(message)) },
	})
}

type getFunc func(ctx context.Context, target, byteRange string) (*http.Response, []byte, error)

// getter asks the server at addr for a path, or a range of its file.
func getter(addr net.Addr) getFunc {
	var dialer net.Dialer
	client := &http.Client{
		// Without a dialer of its own, the client uses the browser's fetch.
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, addr.Network(), addr.String())
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(ctx context.Context, target, byteRange string) (*http.Response, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr.String()+target, nil)
		if err != nil {
			return nil, nil, err
		}
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		body, err := io.ReadAll(res.Body)
		return res, body, errors.Join(err, res.Body.Close())
	}
}

// answer calls the function of JS with the answer to a request: its status, its
// headers as pairs, and its body.
func answer(ctx context.Context, get getFunc, target, byteRange string, tell js.Value) {
	res, body, err := get(ctx, target, byteRange)
	if err != nil {
		tell.Invoke(http.StatusBadGateway, []any{}, err.Error())
		return
	}
	headers := []any{}
	for name, values := range res.Header {
		headers = append(headers, []any{name, strings.Join(values, ", ")})
	}
	content := js.Global().Get("Uint8Array").New(len(body))
	js.CopyBytesToJS(content, body)
	tell.Invoke(res.StatusCode, headers, content)
}

type compiler interface {
	Compile(ctx context.Context, name string, source []byte) (string, error)
}

// compilerFor is the development compiler of an app, as cmd/udone has it.
func compilerFor(m npm.Manifest, host js.Value) (compiler, error) {
	runtime, err := importmap.Runtime(m.Udone.Plugins)
	if err != nil {
		return nil, err
	}
	if runtime == importmap.SolidPlugin {
		return solid{host}, nil
	}
	return jsx.Compiler{
		ImportSource: importmap.JSXImportSource(runtime),
		Refresh:      slices.Contains(m.Udone.Plugins, importmap.ReactRefreshPlugin),
	}, nil
}

// solid compiles with the compiler that Solid publishes, which worker.js runs:
// here it would be WebAssembly interpreted in WebAssembly.
type solid struct{ host js.Value }

func (s solid) Compile(ctx context.Context, name string, source []byte) (string, error) {
	if ext := path.Ext(name); ext == ".tsx" || ext == ".jsx" {
		result := s.host.Call("compileSolid", name, string(source))
		if message := result.Get("error"); message.Truthy() {
			return "", errors.New(message.String())
		}
		// It leaves the types.
		name, source = strings.TrimSuffix(name, ext)+".ts", []byte(result.Get("code").String())
	}
	return jsx.Compiler{}.Compile(ctx, name, source)
}

// noPackages refuses what a new js.importmap.json needs: the packages, and the
// production compiler.
type noPackages struct{}

var errNoPackages = errors.New("js.importmap.json does not cover what the app imports: run udone tidy")

func (noPackages) Fetch(context.Context, string, string, []npm.Package) error { return errNoPackages }

func (noPackages) Compile(context.Context, string, []byte) (string, error) { return "", errNoPackages }
