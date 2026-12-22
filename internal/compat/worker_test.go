package compat_test

import (
	"testing"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/stretchr/testify/assert"
)

func TestPointWorkers(t *testing.T) {
	tests := map[string]struct {
		code, want string // want is empty for code left as it is
	}{
		"a TypeScript worker": {
			code: `new Worker(new URL("./w.ts", import.meta.url), { type: "module" })`,
			want: `new Worker(new URL("/to/src/a/w.ts", import.meta.url), { type: "module" })`,
		},
		"its URL kept apart from what starts it": {
			code: `const u = new URL('../w.tsx', import.meta.url); new Worker(u);`,
			want: `const u = new URL("/to/src/w.tsx", import.meta.url); new Worker(u);`,
		},
		"from the root": {
			code: `new Worker(new URL("/src/w.ts", import.meta.url))`,
			want: `new Worker(new URL("/to/src/w.ts", import.meta.url))`,
		},
		"a shared worker in JavaScript, a module": {
			code: `new SharedWorker(new URL("./w.js", import.meta.url), { name: "n", type: 'module' })`,
			want: `new SharedWorker(new URL("/to/src/a/w.js", import.meta.url), { name: "n", type: 'module' })`,
		},
		"a module with braces in its options": {
			code: "new Worker(new URL(\"./w.js\", import.meta.url,), { name: `pool-${`}${i}`}`, a: { b: \"}\" }, type: \"module\" })",
			want: "new Worker(new URL(\"/to/src/a/w.js\", import.meta.url,), { name: `pool-${`}${i}`}`, a: { b: \"}\" }, type: \"module\" })",
		},
		"a classic worker before a module's options": {
			code: `new Worker(new URL("./w.js", import.meta.url), { name: "}" }); f({ type: "module" })`,
		},
		"a worklet in JavaScript": {
			code: `ctx.audioWorklet.addModule(new URL("./w.js", import.meta.url).href)`,
			want: `ctx.audioWorklet.addModule(new URL("/to/src/a/w.js", import.meta.url).href)`,
		},
		"several": {
			code: `f(new URL("./a.ts", import.meta.url), new URL("./i.svg", import.meta.url), new URL("./b.ts", import.meta.url))`,
			want: `f(new URL("/to/src/a/a.ts", import.meta.url), new URL("./i.svg", import.meta.url), new URL("/to/src/a/b.ts", import.meta.url))`,
		},
		"a classic worker in JavaScript": {code: `new Worker(new URL("./w.js", import.meta.url))`},
		"a service worker":               {code: `navigator.serviceWorker.register(new URL("./sw.js", import.meta.url), { type: "module" })`},
		"an image":                       {code: `new URL("./logo.svg", import.meta.url)`},
		"another base":                   {code: `new Worker(new URL("./w.ts", location.href))`},
		"another site":                   {code: `new Worker(new URL("https://example.test/w.ts", import.meta.url))`},
		"one that is not there":          {code: `new Worker(new URL("./gone.ts", import.meta.url))`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got := compat.PointWorkers("src/a/main.ts", tt.code, func(file string) (string, bool) {
				return "/to/" + file, file != "src/a/gone.ts"
			})

			want := tt.want
			if want == "" {
				want = tt.code
			}
			assert.Equal(t, want, got)
		})
	}
}
