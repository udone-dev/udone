package importmap_test

import (
	"path/filepath"
	"testing"

	"github.com/foalk-inc/udone/internal/apptest"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEntries(t *testing.T) {
	tests := map[string]struct {
		page    string
		want    []string
		wantErr string
	}{
		"tsx":                      {page: `<script type="module" src="/src/main.tsx"></script>`, want: []string{"src/main.tsx"}},
		"ts":                       {page: `<script type="module" src="/src/main.ts"></script>`, want: []string{"src/main.ts"}},
		"js":                       {page: `<script src="/lib/a.js"></script><script type="module" src="/src/main.js"></script>`, want: []string{"src/main.js"}},
		"attrs":                    {page: `<script defer src="/src/a.jsx" type="module">`, want: []string{"src/a.jsx"}},
		"several":                  {page: `<script type="module" src="/src/a.ts"></script><script type="module" src="/src/b.ts"></script>`, want: []string{"src/a.ts", "src/b.ts"}},
		"inline":                   {page: `<script type="module">import "/src/a.ts"</script>`, wantErr: "no <script"},
		"none":                     {page: `<p>hi</p>`, wantErr: "no <script"},
		"outside":                  {page: `<script type="module" src="/../x.ts"></script>`, wantErr: "not a file of the app"},
		"no file":                  {page: `<script type="module" src="/src"></script>`, wantErr: "not a file of the app"},
		"a test":                   {page: `<script type="module" src="/src/a_test.ts"></script>`, wantErr: "which is a test"},
		"relative":                 {page: `<script type="module" src="./src/main.tsx"></script>`, want: []string{"src/main.tsx"}},
		"relative without ./":      {page: `<script type="module" src="src/main.tsx"></script>`, want: []string{"src/main.tsx"}},
		"unquoted":                 {page: `<script type=module src=/src/main.tsx></script>`, want: []string{"src/main.tsx"}},
		"type in upper case":       {page: `<SCRIPT TYPE="Module" SRC="/src/main.tsx"></SCRIPT>`, want: []string{"src/main.tsx"}},
		"in a comment":             {page: `<!-- <script type="module" src="/src/old.tsx"></script> --><script type="module" src="/src/main.tsx"></script>`, want: []string{"src/main.tsx"}},
		"in a script's text":       {page: `<script>let s = '<script type="module" src="/src/x.tsx">'</script><script type="module" src="/src/main.tsx"></script>`, want: []string{"src/main.tsx"}},
		"another site's":           {page: `<script type="module" src="https://cdn.example/x.js"></script><script type="module" src="//cdn.example/y.js"></script><script type="module" src="/src/main.tsx"></script>`, want: []string{"src/main.tsx"}},
		"a query":                  {page: `<script type="module" src="/src/main.tsx?v=2"></script>`, want: []string{"src/main.tsx"}},
		"relative, out of the app": {page: `<script type="module" src="../x.ts"></script>`, wantErr: "not a file of the app"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			files := map[string]string{"index.html": tt.page}
			for _, w := range tt.want {
				files[w] = ""
			}
			app := apptest.App(t, files)

			got, err := importmap.Entries(app)

			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			var want []string
			for _, w := range tt.want {
				want = append(want, filepath.Join(app, filepath.FromSlash(w)))
			}
			assert.Equal(t, want, got)
		})
	}
}

func TestInlineModules(t *testing.T) {
	page := `<script type="module" src="/src/main.tsx"></script>
<script type=module>import "a";</script>
<script TYPE="Module">import "b";</script>
<script>import "classic";</script>
<!-- <script type="module">import "commented";</script> -->
<script type="module"></script>`

	got := importmap.InlineModules([]byte(page))

	assert.Equal(t, []string{`import "a";`, `import "b";`}, got,
		"module scripts with code and no src, their attributes as a browser reads them")
}

func TestEntries_NoPage(t *testing.T) {
	dir := t.TempDir()

	_, err := importmap.Entries(dir)

	assert.ErrorContains(t, err, dir+" has no index.html: add the app's page, with <!-- importmap -->")
}

func TestCompiled(t *testing.T) {
	for ext, want := range map[string]bool{".tsx": true, ".ts": true, ".jsx": true, ".js": false, ".css": false, "": false} {
		assert.Equal(t, want, importmap.Compiled(ext), ext)
	}
}
