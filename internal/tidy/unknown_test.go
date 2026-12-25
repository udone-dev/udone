package tidy

import (
	"testing"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/stretchr/testify/assert"
)

func TestInsteadOf(t *testing.T) {
	tests := map[string]struct {
		key, target string
		want        string
	}{
		"JSR":               {key: "@std/async", target: "jsr:@std/async@^1", want: `declare it in package.json as "@std/async": "jsr:^1"`},
		"JSR without range": {key: "@std/async", target: "jsr:@std/async", want: `declare it in package.json as "@std/async": "jsr:*"`},
		"JSR's subpaths":    {key: "@std/async/", target: "jsr:/@std/async@^1/", want: `declare it in package.json as "@std/async": "jsr:^1"`},
		"JSR's one module":  {key: "delay", target: "jsr:@std/async@^1/delay", want: `declare it in package.json as "@std/async": "jsr:^1" and import it as "@std/async/delay"`},
		"JSR by other name": {key: "async", target: "jsr:@std/async@^1", want: `declare it in package.json as "@std/async": "jsr:^1" and import it as "@std/async"`},
		"npm by other name": {key: "short", target: "npm:long@^1", want: "declare the package in package.json and import it by its own name"},
		"URL":               {key: "oak", target: "https://deno.land/x/oak@v12/mod.ts", want: "import the package from npm or JSR instead, declared in package.json"},
		"file":              {key: "@lib/", target: "../", want: insteadOfAlias},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, insteadOf(compat.Alias{File: "deno.json", Key: tt.key, Target: tt.target}))
		})
	}
}
