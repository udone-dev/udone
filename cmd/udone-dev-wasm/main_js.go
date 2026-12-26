//go:build js && wasm

// Command udone-dev-wasm is udone dev for a browser's Web Worker; see
// README.md.
package main

import (
	"cmp"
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
	host.Call("listening", js.FuncOf(requests(ctx, ln.Addr())))
	return dev.Serve(ctx, ln, dev.Options{
		Compiler: compiler, Production: noRecord{}, AppDir: app,
		LockID: importmap.LockID(lock), Packages: packages, Declared: declared,
		CDN: "https://cdn.jsdelivr.net/npm/", Log: log, Out: os.Stdout,
		Updates: func(message []byte) { host.Call("update", string(message)) },
	})
}

// requests is the function that JS calls with a path and a function for the
// answer: its status, its headers as pairs, and its body.
func requests(ctx context.Context, addr net.Addr) func(js.Value, []js.Value) any {
	var dialer net.Dialer
	client := &http.Client{
		// Without a dialer of its own, the client uses the browser's fetch.
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, addr.Network(), addr.String())
		}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	get := func(target string) (*http.Response, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr.String()+target, nil)
		if err != nil {
			return nil, nil, err
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		body, err := io.ReadAll(res.Body)
		return res, body, cmp.Or(err, res.Body.Close())
	}
	return func(_ js.Value, args []js.Value) any {
		target, answer := args[0].String(), args[1]
		go func() {
			res, body, err := get(target)
			if err != nil {
				answer.Invoke(http.StatusBadGateway, []any{}, err.Error())
				return
			}
			headers := []any{}
			for name, values := range res.Header {
				headers = append(headers, []any{name, strings.Join(values, ", ")})
			}
			content := js.Global().Get("Uint8Array").New(len(body))
			js.CopyBytesToJS(content, body)
			answer.Invoke(res.StatusCode, headers, content)
		}()
		return nil
	}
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

// noRecord stands for the production compiler, which only a new
// js.importmap.json needs.
type noRecord struct{}

func (noRecord) Compile(context.Context, string, []byte) (string, error) {
	return "", errors.New("js.importmap.json does not cover the app: run udone tidy")
}
