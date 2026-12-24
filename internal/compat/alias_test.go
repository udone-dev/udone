package compat

import (
	"testing"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/stretchr/testify/assert"
)

func TestFindAlias(t *testing.T) {
	tests := map[string]struct {
		files     map[string]string
		specifier string
		want      Alias
	}{
		"prefix of deno.json": {
			files:     map[string]string{"deno.json": `{"imports": {"@brand/": "../"}}`},
			specifier: "@brand/catalog/catalog.json",
			want:      Alias{File: "deno.json", Key: "@brand/", Target: "../"},
		},
		"subpath of a package": {
			files:     map[string]string{"deno.json": `{"imports": {"@std/async": "jsr:@std/async@^1"}}`},
			specifier: "@std/async/delay",
			want:      Alias{File: "deno.json", Key: "@std/async", Target: "jsr:@std/async@^1"},
		},
		"comments and trailing commas": {
			files:     map[string]string{"tsconfig.app.json": "{\"compilerOptions\": {\"paths\": { // ours\n\"@lib/*\": [\"./lib/*\",],\n},},}"},
			specifier: "@lib/a",
			want:      Alias{File: "tsconfig.app.json", Key: "@lib/*", Target: "./lib/*"},
		},
		"the longest": {
			files:     map[string]string{"tsconfig.json": `{"compilerOptions": {"paths": {"@lib/*": ["./a/*"], "@lib/ui/*": ["./b/*"]}}}`},
			specifier: "@lib/ui/button",
			want:      Alias{File: "tsconfig.json", Key: "@lib/ui/*", Target: "./b/*"},
		},
		"another name that starts the same": {
			files:     map[string]string{"deno.json": `{"imports": {"lib": "./lib.ts"}}`},
			specifier: "library",
		},
		"the exact one of two as long": {
			files:     map[string]string{"tsconfig.json": `{"compilerOptions": {"paths": {"@lib/*": ["./a/*"], "@lib/a": ["./b.ts"]}}}`},
			specifier: "@lib/a",
			want:      Alias{File: "tsconfig.json", Key: "@lib/a", Target: "./b.ts"},
		},
		"subpath of a file": {
			files:     map[string]string{"tsconfig.json": `{"compilerOptions": {"paths": {"lib": ["./src/lib.ts"]}}}`},
			specifier: "lib/foo",
		},
		"other than after the wildcard": {
			files:     map[string]string{"tsconfig.json": `{"compilerOptions": {"paths": {"@acme/*.css": ["./styles/*.css"]}}}`},
			specifier: "@acme/ui",
		},
		"a path for every import": {
			files:     map[string]string{"tsconfig.json": `{"compilerOptions": {"paths": {"*": ["./types/*"]}}}`},
			specifier: "nope",
		},
		"a file that does not parse": {
			files:     map[string]string{"deno.json": `{"imports": `},
			specifier: "nope",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := FindAlias(apptest.App(t, tt.files), tt.specifier)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want != Alias{}, ok)
		})
	}
}
