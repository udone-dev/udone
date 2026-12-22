package compat_test

import (
	"strings"
	"testing"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRewriteSpecifiers(t *testing.T) {
	upper := func(specifier string) string { return strings.ToUpper(specifier) }
	tests := map[string]struct {
		code    string
		want    []string
		wantNot []string
	}{
		"imports, exports and import() where they are written": {
			code: `import a from "a"; export { b } from "./b.js"; import("c"); const s = "not";`,
			want: []string{`import a from "A";`, `export { b } from "./B.JS";`, `import("C");`, `const s = "not";`},
		},
		"nothing to change": {
			code: `const x = 1;`,
			want: []string{`const x = 1;`},
		},
		"a module scanImports cannot read is printed anew": {
			code:    `import a from "a"; const b = require("b"); export default a + b;`,
			want:    []string{`"A"`},
			wantNot: []string{`from "a"`},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := compat.RewriteSpecifiers(tt.code, upper)

			require.NoError(t, err)
			for _, w := range tt.want {
				assert.Contains(t, got, w)
			}
			for _, w := range tt.wantNot {
				assert.NotContains(t, got, w)
			}
		})
	}
}
