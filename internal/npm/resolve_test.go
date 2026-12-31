package npm

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_Resolve_FromLock(t *testing.T) {
	lock, err := os.ReadFile(filepath.Join("..", "..", "examples", "react", "js.lock"))
	require.NoError(t, err)
	manifest, err := os.ReadFile(filepath.Join("..", "..", "examples", "react", "package.json"))
	require.NoError(t, err)
	declared, err := ParseManifest(manifest)
	require.NoError(t, err)
	client := NewClient(Registries{}, 0, slog.New(slog.DiscardHandler))

	packages, written, err := client.Resolve(t.Context(), declared.Reqs(), lock, true)

	require.NoError(t, err, "a frozen resolve needs no registry")
	assert.Len(t, packages, 7)
	assert.Equal(t, strings.ReplaceAll(string(lock), "\r\n", "\n"), string(written))

	_, again, err := client.Resolve(t.Context(), declared.Reqs(), lock, false)
	require.NoError(t, err, "nor does tidy ask, when the lock has all")
	assert.Equal(t, string(written), string(again))
}

// fakeIntegrity is the hash fakeRegistry gives of every archive.
var fakeIntegrity = "sha512-" + strings.Repeat("A", 86) + "=="

// fakeRegistry holds documents: by package and version, its fields, or null.
type fakeRegistry map[string]map[string]string

func (f fakeRegistry) fetch(_ context.Context, name string) (*document, error) {
	versions, ok := f[name]
	if !ok {
		return nil, notOnNPM(name, statusError(http.StatusNotFound))
	}
	d := &document{Tags: map[string]string{}, Versions: map[string]*published{}, Time: loose[string]{}}
	newest := release{}
	for version, fields := range versions {
		if tag, ok := strings.CutPrefix(version, "tag:"); ok {
			d.Tags[tag] = fields
			continue
		}
		if fields == "null" {
			d.Versions[version] = nil
			continue
		}
		info := &published{}
		if err := json.Unmarshal([]byte("{"+fields+"}"), info); err != nil {
			return nil, err
		}
		info.Dist.Integrity = fakeIntegrity
		d.Versions[version] = info
		d.Time[version] = "2020-01-01T00:00:00.000Z"
		if strings.Contains(fields, "NEW") {
			d.Time[version] = "2026-01-01T00:00:00.000Z"
		}
		if v, _ := parseRelease(version); len(v.prerelease) == 0 && v.compare(newest) > 0 {
			newest = v
		}
	}
	if d.Tags["latest"] == "" {
		d.Tags["latest"] = newest.String()
	}
	return d, nil
}

func TestResolving(t *testing.T) {
	deps := func(list string) string { return `"dependencies":{` + list + `}` }
	peers := func(list string) string { return `"peerDependencies":{` + list + `}` }
	optional := func(list string) string { return `"optionalDependencies":{` + list + `}` }
	tests := map[string]struct {
		registry fakeRegistry
		reqs     []string
		pinned   map[string]pin
		before   string
		want     []string
		warns    int
		wantErr  []string
	}{
		"the newest in range": {
			registry: fakeRegistry{"a": {"1.0.0": "", "1.10.0": "", "1.9.0": "", "2.0.0": ""}},
			reqs:     []string{"a@^1.0.0"}, want: []string{"a@1.10.0"},
		},
		"the one tagged latest before a newer one": {
			registry: fakeRegistry{"a": {"1.0.0": "", "1.1.0": "", "tag:latest": "1.0.0"}},
			reqs:     []string{"a@^1.0.0"}, want: []string{"a@1.0.0"},
		},
		"a tag": {
			registry: fakeRegistry{"a": {"1.0.0": "", "2.0.0-beta.1": "", "tag:next": "2.0.0-beta.1"}},
			reqs:     []string{"a@next"}, want: []string{"a@2.0.0-beta.1"},
		},
		"the locked version stays": {
			registry: fakeRegistry{"a": {"1.0.0": "", "1.1.0": ""}},
			reqs:     []string{"a@^1.0.0"}, pinned: map[string]pin{"a": {version: "1.0.0", integrity: fakeIntegrity}}, want: []string{"a@1.0.0"},
		},
		"a locked version stays though its tag moved": {
			registry: fakeRegistry{"a": {"1.0.0": deps(`"b":"next"`), "2.0.0": ""}, "b": {"1.0.0": "", "2.0.0": "", "tag:next": "2.0.0"}},
			reqs:     []string{"a@latest"}, want: []string{"a@1.0.0", "b@1.0.0"},
			pinned: map[string]pin{"a": {version: "1.0.0", ranges: []string{"latest"}}, "b": {version: "1.0.0"}},
		},
		"a locked version moves for the tag of a package that moved": {
			registry: fakeRegistry{"a": {"1.0.0": deps(`"b":"^1.0.0"`), "2.0.0": deps(`"b":"next"`)}, "b": {"1.0.0": "", "2.0.0": "", "tag:next": "2.0.0"}},
			reqs:     []string{"a@^2.0.0"}, want: []string{"a@2.0.0", "b@2.0.0"},
			pinned: map[string]pin{"a": {version: "1.0.0"}, "b": {version: "1.0.0"}},
		},
		"a locked version moves for another tag": {
			registry: fakeRegistry{"a": {"1.0.0": "", "2.0.0": "", "tag:next": "2.0.0", "tag:latest": "1.0.0"}},
			reqs:     []string{"a@next"}, want: []string{"a@2.0.0"},
			pinned: map[string]pin{"a": {version: "1.0.0", ranges: []string{"latest"}}},
		},
		"a locked prerelease stays for any": {
			registry: fakeRegistry{"a": {"1.9.0": "", "2.0.0-beta.6": ""}},
			reqs:     []string{"a@*"}, want: []string{"a@2.0.0-beta.6"},
			pinned: map[string]pin{"a": {version: "2.0.0-beta.6"}},
		},
		"a version with a build": {
			registry: fakeRegistry{"a": {"1.0.0+b1": "", "tag:latest": "1.0.0+b1"}},
			reqs:     []string{"a@^1.0.0"}, want: []string{"a@1.0.0+b1"},
		},
		"a locked version out of range moves": {
			registry: fakeRegistry{"a": {"1.0.0": "", "2.1.0": ""}},
			reqs:     []string{"a@^2.0.0"}, pinned: map[string]pin{"a": {version: "1.0.0", integrity: fakeIntegrity}}, want: []string{"a@2.1.0"},
		},
		"a locked version whose archive is another": {
			registry: fakeRegistry{"a": {"1.0.0": "", "1.1.0": ""}},
			reqs:     []string{"a@^1.0.0"}, pinned: map[string]pin{"a": {version: "1.0.0", integrity: "sha512-other"}},
			wantErr: []string{"a@1.0.0", "sha512-other", "tidy -u"},
		},
		"one version for every range of a name": {
			registry: fakeRegistry{
				"a": {"1.0.0": deps(`"c":"^1.0.0"`)}, "b": {"1.0.0": deps(`"c":"~1.2.0"`)},
				"c": {"1.0.0": "", "1.2.5": "", "1.9.0": ""},
			},
			reqs: []string{"a@1", "b@1"}, want: []string{"a@1.0.0", "b@1.0.0", "c@1.2.5"},
		},
		"what only a version not taken asks for is left out": {
			registry: fakeRegistry{
				"a": {"1.0.0": deps(`"b":"^1.0.0"`)}, "z": {"1.0.0": deps(`"b":"1.0.0"`)},
				"b": {"1.0.0": "", "1.5.0": deps(`"gone":"1"`)}, "gone": {"1.0.0": ""},
			},
			reqs: []string{"a@1", "z@1"}, want: []string{"a@1.0.0", "b@1.0.0", "z@1.0.0"},
		},
		"ranges no version is in": {
			registry: fakeRegistry{
				"a": {"1.0.0": deps(`"c":"^1.0.0"`)}, "b": {"1.0.0": deps(`"c":"^2.0.0"`)},
				"c": {"1.0.0": "", "2.0.0": ""},
			},
			reqs: []string{"a@1", "b@1"}, wantErr: []string{"no version of c", "a@1.0.0 asks for ^1.0.0", "b@1.0.0 asks for ^2.0.0"},
		},
		"an older version of what asks, when the newest leaves no version": {
			registry: fakeRegistry{
				"chart": {"1.0.0": deps(`"kit":"^1.0.0","c":"1.2.0"`)},
				"kit":   {"1.0.0": deps(`"c":"^1.1.0"`), "1.1.0": deps(`"c":"^1.2.0"`), "1.2.0": deps(`"c":"^1.4.0"`)},
				"c":     {"1.2.0": "", "1.4.0": ""},
			},
			reqs: []string{"chart@1"}, want: []string{"chart@1.0.0", "kit@1.1.0", "c@1.2.0"},
		},
		"an older version of what package.json asks for, only when no other helps": {
			registry: fakeRegistry{
				"a": {"1.0.0": deps(`"c":"^1.0.0"`), "1.1.0": deps(`"c":"^2.0.0"`)}, "b": {"1.0.0": deps(`"c":"^1.0.0"`)},
				"c": {"1.0.0": "", "2.0.0": ""},
			},
			reqs: []string{"a@^1.0.0", "b@1"}, want: []string{"a@1.0.0", "b@1.0.0", "c@1.0.0"},
		},
		"an older version is out of the range asked for": {
			registry: fakeRegistry{
				"a": {"1.0.0": "", "1.1.0": deps(`"c":"^2.0.0"`)}, "b": {"1.0.0": deps(`"c":"^1.0.0"`)},
				"c": {"1.0.0": "", "2.0.0": ""},
			},
			reqs: []string{"a@^1.1.0", "b@1"}, wantErr: []string{"no version of c", "a@1.1.0 asks for ^2.0.0"},
		},
		"locked versions move when they leave no version": {
			registry: fakeRegistry{
				"a": {"1.0.0": deps(`"c":"1.0.0"`), "1.1.0": deps(`"c":"2.0.0"`)}, "b": {"1.0.0": deps(`"c":"2.0.0"`)},
				"c": {"1.0.0": "", "2.0.0": ""}, "d": {"1.0.0": "", "1.1.0": ""},
			},
			reqs: []string{"a@^1.0.0", "b@1", "d@1"}, want: []string{"a@1.1.0", "b@1.0.0", "c@2.0.0", "d@1.0.0"},
			pinned: map[string]pin{"a": {version: "1.0.0"}, "c": {version: "1.0.0"}, "d": {version: "1.0.0"}},
		},
		"types may differ": {
			registry: fakeRegistry{
				"@types/a": {"1.0.0": deps(`"c":"^1.0.0","@types/b":"1"`)}, "@types/b": {"1.0.0": "", "2.0.0": ""},
				"c": {"1.0.0": "", "2.0.0": ""},
			},
			reqs: []string{"@types/a@1", "@types/b@2", "c@2"}, want: []string{"@types/a@1.0.0", "@types/b@2.0.0", "c@2.0.0"},
		},
		"a peer is brought": {
			registry: fakeRegistry{"a": {"1.0.0": peers(`"p":">=1"`)}, "p": {"1.0.0": "", "2.0.0": ""}},
			reqs:     []string{"a@1"}, want: []string{"a@1.0.0", "p@2.0.0"},
		},
		"a peer of another version is warned of": {
			registry: fakeRegistry{"a": {"1.0.0": peers(`"p":"^1.0.0"`)}, "p": {"1.0.0": "", "2.0.0": ""}},
			reqs:     []string{"a@1", "p@2"}, want: []string{"a@1.0.0", "p@2.0.0"}, warns: 1,
		},
		"a peer no version satisfies is left out": {
			registry: fakeRegistry{"a": {"1.0.0": peers(`"p":"^5.0.0"`)}, "p": {"1.0.0": ""}},
			reqs:     []string{"a@1"}, want: []string{"a@1.0.0"}, warns: 1,
		},
		"a peer that rules out what brought it": {
			registry: fakeRegistry{
				"x": {"1.4.0": "", "1.5.0": deps(`"y":"^1.0.0"`)}, "y": {"1.0.0": peers(`"x":"~1.4.0"`)},
			},
			reqs: []string{"x@^1.0.0"}, want: []string{"x@1.5.0", "y@1.0.0"}, warns: 1,
		},
		"a peer that rules out what brought it, beside a tag on one published lately": {
			registry: fakeRegistry{
				"x": {"1.4.0": "", "1.5.0": deps(`"y":"^1.0.0"`)}, "y": {"1.0.0": peers(`"x":"~1.4.0"`)},
				"a": {"1.0.0": "", "1.1.0": `"x":"NEW"`, "tag:latest": "1.1.0"},
			},
			before: "2025-01-01T00:00:00Z",
			reqs:   []string{"x@^1.0.0", "a@latest"}, want: []string{"a@1.0.0", "x@1.5.0", "y@1.0.0"}, warns: 1,
		},
		"a peer whose versions were published lately": {
			registry: fakeRegistry{"a": {"1.0.0": peers(`"p":"^1.2.0"`)}, "p": {"1.0.0": "", "1.2.0": `"x":"NEW"`}},
			reqs:     []string{"a@1"}, before: "2025-01-01T00:00:00Z", wantErr: []string{"a@1.0.0 asks for p@^1.2.0", "-min-age"},
		},
		"a peer that is a dependency too": {
			registry: fakeRegistry{
				"x":     {"1.0.0": deps(`"react":"^17.0.0"`) + "," + peers(`"react":"^17.0.0 || ^18.0.0"`)},
				"react": {"17.0.2": "", "18.3.1": ""},
			},
			reqs: []string{"x@1", "react@^18.0.0"}, want: []string{"react@18.3.1", "x@1.0.0"},
		},
		"an optional dependency is brought": {
			registry: fakeRegistry{"a": {"1.0.0": optional(`"o":"^1.0.0"`)}, "o": {"1.0.0": "", "2.0.0": ""}},
			reqs:     []string{"a@1"}, want: []string{"a@1.0.0", "o@1.0.0"},
		},
		"an optional dependency the registry does not have is left out": {
			registry: fakeRegistry{"a": {"1.0.0": optional(`"gone":"^1.0.0"`)}},
			reqs:     []string{"a@1"}, want: []string{"a@1.0.0"}, warns: 1,
		},
		"an optional dependency no version satisfies is left out": {
			registry: fakeRegistry{"a": {"1.0.0": optional(`"o":"^5.0.0"`)}, "o": {"1.0.0": ""}},
			reqs:     []string{"a@1"}, want: []string{"a@1.0.0"}, warns: 1,
		},
		"a package the registry does not have, asked for as a dependency too": {
			registry: fakeRegistry{"a": {"1.0.0": optional(`"gone":"1"`)}, "b": {"1.0.0": deps(`"gone":"1"`)}},
			reqs:     []string{"a@1", "b@1"}, wantErr: []string{"npm has no package gone"},
		},
		"an optional dependency that is not in the registry": {
			registry: fakeRegistry{"a": {"1.0.0": optional(`"b":"github:x/b"`)}}, reqs: []string{"a@1"}, wantErr: []string{"a@1.0.0 depends on b", "github:x/b"},
		},
		"an optional peer is not brought": {
			registry: fakeRegistry{"a": {"1.0.0": peers(`"p":"1"`) + `,"peerDependenciesMeta":{"p":{"optional":true}}`}, "p": {"1.0.0": ""}},
			reqs:     []string{"a@1"}, want: []string{"a@1.0.0"},
		},
		"an optional peer that is there is held to its range": {
			registry: fakeRegistry{"a": {"1.0.0": peers(`"p":"~1.0.0"`) + `,"peerDependenciesMeta":{"p":{"optional":true}}`}, "p": {"1.0.0": "", "1.5.0": ""}},
			reqs:     []string{"a@1", "p@1"}, want: []string{"a@1.0.0", "p@1.0.0"},
		},
		"an alias": {
			registry: fakeRegistry{"a": {"1.0.0": deps(`"b-old":"npm:@s/b@^1.0.0"`)}, "@s/b": {"1.0.0": "", "2.0.0": ""}},
			reqs:     []string{"a@1"}, want: []string{"@s/b@1.0.0", "a@1.0.0"},
		},
		"a bundled dependency is in the archive": {
			registry: fakeRegistry{"a": {"1.0.0": deps(`"b":"1"`) + `,"bundleDependencies":["b"]`}},
			reqs:     []string{"a@1"}, want: []string{"a@1.0.0"},
		},
		"not one published lately": {
			registry: fakeRegistry{"a": {"1.0.0": "", "1.1.0": `"x":"NEW"`}},
			reqs:     []string{"a@^1.0.0"}, before: "2025-01-01T00:00:00Z", want: []string{"a@1.0.0"},
		},
		"a tag on one published lately": {
			registry: fakeRegistry{"a": {"1.0.0": "", "1.1.0": `"x":"NEW"`, "2.0.0": "", "tag:stable": "1.1.0"}},
			reqs:     []string{"a@stable"}, before: "2025-01-01T00:00:00Z", want: []string{"a@1.0.0"},
		},
		"all published lately": {
			registry: fakeRegistry{"a": {"1.1.0": `"x":"NEW"`}},
			reqs:     []string{"a@^1.0.0"}, before: "2025-01-01T00:00:00Z", wantErr: []string{"package.json asks for a@^1.0.0", "-min-age"},
		},
		"no such version": {
			registry: fakeRegistry{"a": {"1.0.0": ""}}, reqs: []string{"a@^3.0.0"}, wantErr: []string{"a@^3.0.0", "no version satisfies"},
		},
		"a version the registry gives as null": {
			registry: fakeRegistry{"a": {"1.0.0": "null"}}, reqs: []string{"a@^1.0.0"}, wantErr: []string{"a@^1.0.0", "no version satisfies"},
		},
		"a package only style sheets import, without its dependencies": {
			registry: fakeRegistry{"shadcn": {"4.0.0": deps(`"cn":"^0.2.4"`)}, "cn": {"0.2.4": "", "0.5.2": ""}},
			reqs:     []string{"sheets:shadcn@^4.0.0", "cn@^0.5.2"}, want: []string{"shadcn@4.0.0", "cn@0.5.2"},
		},
		"a package only style sheets import, that another depends on": {
			registry: fakeRegistry{"a": {"1.0.0": deps(`"s":"^1.0.0"`)}, "s": {"1.0.0": deps(`"b":"^1.0.0"`)}, "b": {"1.0.0": ""}},
			reqs:     []string{"a@^1.0.0", "sheets:s@^1.0.0"}, want: []string{"a@1.0.0", "s@1.0.0", "b@1.0.0"},
		},
		"a dependency that is not in the registry": {
			registry: fakeRegistry{"a": {"1.0.0": deps(`"b":"github:x/b"`)}}, reqs: []string{"a@1"}, wantErr: []string{"a@1.0.0 depends on b", "github:x/b"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := &resolving{fetch: tt.registry.fetch, documents: map[string]*document{}, pinned: tt.pinned}
			if tt.before != "" {
				var err error
				r.before, err = time.Parse(time.RFC3339, tt.before)
				require.NoError(t, err)
			}
			roots, err := rootsOf(tt.reqs)
			require.NoError(t, err)

			chosen, err := r.run(t.Context(), roots)

			if tt.wantErr != nil {
				for _, want := range tt.wantErr {
					assert.ErrorContains(t, err, want)
				}
				return
			}
			require.NoError(t, err)
			var got []string
			for name, c := range chosen {
				got = append(got, name+"@"+c.version)
			}
			assert.ElementsMatch(t, tt.want, got)
			assert.Len(t, r.warnings(chosen), tt.warns)
			packages, lock, err := r.lock(roots, chosen, Public)
			require.NoError(t, err)
			again, printed, err := readLock(tt.reqs, lock, Public.JSR, true)
			require.NoError(t, err, "dev reads the lock: %s", lock)
			assert.Equal(t, string(lock), string(printed))
			assert.Len(t, again, len(packages))
		})
	}
}

// Declaring another dependency resolves anew, and must not take another
// archive for a version that is locked: js.lock's hash is what tells.
func TestClient_Resolve_LockedIntegrity(t *testing.T) {
	served := "sha512-" + strings.Repeat("B", 86) + "=="
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		_, err := fmt.Fprintf(w, `{"dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{"dist":{"tarball":"https://x.test/%s.tgz","integrity":%q}}}}`, name, served)
		assert.NoError(t, err)
	}))
	defer registry.Close()
	client := NewClient(Registries{NPM: registry.URL + "/", JSR: Public.JSR}, 0, slog.New(slog.DiscardHandler))
	_, lock, err := client.Resolve(t.Context(), []string{"a@^1.0.0"}, nil, false)
	require.NoError(t, err)

	_, _, err = client.Resolve(t.Context(), []string{"a@^1.0.0", "b@^1.0.0"}, lock, false)
	require.NoError(t, err, "the same archive")

	served = "sha512-" + strings.Repeat("C", 86) + "=="
	_, _, err = client.Resolve(t.Context(), []string{"a@^1.0.0", "b@^1.0.0"}, lock, false)
	assert.ErrorContains(t, err, "a@1.0.0: the registry gives the integrity")

	_, updated, err := client.Resolve(t.Context(), []string{"a@^1.0.0", "b@^1.0.0"}, nil, false)
	require.NoError(t, err, "tidy -u resolves without the lock")
	assert.Contains(t, string(updated), served)
}
