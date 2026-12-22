package build

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/tailwind"
)

// hostedSheetNamespace holds, in a join, the style sheets of packages, by
// their file in the record.
const hostedSheetNamespace = "udone-hosted-sheet"

// sheetJoiner writes a plain style sheet of the app with the sheets it
// @imports joined into it, so that the page gets its style in one request
// rather than one more per @import, each found only once the sheet before it
// has arrived.
type sheetJoiner struct {
	appDir, pkgDir string
	// dir holds the packages' files, relative to the output and ending in /,
	// as hostPackages wrote them.
	dir string
	// made is the production map js.importmap.json records: its Styles name
	// the packages' sheets, and its Integrity their hashes.
	made *importmap.Map
	// locals are the app's local packages, whose sheets an app sheet
	// @imports by their names: see localSheet.
	locals []localpkg.Package
}

// join gives the plain style sheet name of the app, slash-separated from its
// root, minified, with what it @imports joined in where the @import was, as
// esbuild bundles CSS: the app's own plain sheets, and the packages' sheets
// that a bare specifier names, as importmap.Map.Sheet finds them. An @import
// with conditions, such as layer(base) or screen, keeps them as rules around
// what it joined. A sheet that two @imports reach is joined once, at the last,
// which is where the cascade puts it.
//
// Each url() is rebased so that it still names what it named from the sheet
// it was written in: a font of a package is the file below dir, and an image
// of the app the one copied beside its sheet. So is an @import that is left
// as an @import: a sheet Tailwind compiles, a CSS module, or a file the record
// does not have.
//
// A package's sheet is read from the package tree and joined only if its
// bytes have the hash the record gives them, as hostPackages checks the files
// it hosts; comments such as /*! license */ are kept.
//
// CSS lets an @import come only before the rules, so a join moves every
// @import it leaves to the top, ahead of the sheets it joined. Where that
// would put one after a joined sheet's rules ahead of them, as
// @import "./a.css"; @import url(https://cdn.example/x.css); does, the join
// would change which rule wins; join then gives no sheet, but hoisted: the
// @import it would have moved.
func (j sheetJoiner) join(name string) (css []byte, hoisted string, err error) {
	return j.joined(filepath.Join(j.appDir, filepath.FromSlash(name)), "", name)
}

// joinPackage gives the style sheet of a package that specifier names, as
// the record lists it, joined as join joins an app's sheet into a sheet
// written at name: minified, with the package's sheets it @imports joined in
// and each url() rebased to name the package's file as before. Each sheet is
// read from the package tree and checked against the hash the record gives
// it, as join checks them; hoisted is as join gives it. The record must list
// the sheet, as copyApp checks before it links one.
func (j sheetJoiner) joinPackage(specifier, name string) (css []byte, hoisted string, err error) {
	file, _, _ := j.made.Style(specifier)
	return j.joined(file, hostedSheetNamespace, name)
}

// joined bundles the sheet at entry, in namespace, into a sheet written at
// name.
func (j sheetJoiner) joined(entry, namespace, name string) (css []byte, hoisted string, err error) {
	app := os.DirFS(j.appDir)
	sheetDir := path.Dir(name)
	// rebased is url, which the file at from names, as the output's sheet
	// name names it; at gives where a file is in the output.
	rebased := func(from, url string, at func(file string) string) string {
		file, suffix := url, ""
		if i := strings.IndexAny(url, "?#"); i >= 0 {
			file, suffix = url[:i], url[i:]
		}
		return relativeURL(sheetDir, at(path.Join(path.Dir(from), file))) + suffix
	}
	appFile := func(file string) string { return file }
	packageFile := func(file string) string { return j.dir + hostedPath(file) }
	plugin := api.Plugin{Name: "udone-join-sheets", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
			if args.Kind == api.ResolveEntryPoint {
				if namespace == "" {
					return api.OnResolveResult{}, nil
				}
				return api.OnResolveResult{Path: args.Path, Namespace: namespace}, nil
			}
			external := api.OnResolveResult{Path: args.Path, External: true}
			if absoluteURL(args.Path) {
				return external, nil
			}
			if args.Namespace == hostedSheetNamespace {
				// A file of the package, from its sheet in the record.
				if args.Kind == api.ResolveCSSImportRule && !strings.ContainsAny(args.Path, "?#") {
					file := path.Join(path.Dir(args.Importer), args.Path)
					if _, ok := j.made.Integrity[file]; ok && path.Ext(file) == ".css" {
						return api.OnResolveResult{Path: file, Namespace: hostedSheetNamespace}, nil
					}
				}
				external.Path = rebased(args.Importer, args.Path, packageFile)
				return external, nil
			}
			if p, _, ok := localpkg.Holding(j.locals, args.Importer); ok {
				return j.localSheet(p, args)
			}
			rel, err := filepath.Rel(j.appDir, args.Importer)
			if err != nil || !filepath.IsLocal(rel) {
				return external, nil
			}
			importer := filepath.ToSlash(rel)
			if args.Kind == api.ResolveCSSImportRule {
				if importmap.LocalImport(app, args.Path) {
					return j.localImport(importer, args.Path)
				}
				if importmap.PackageImport(app, importer, args.Path) {
					file, _, ok := j.made.Style(args.Path)
					if !ok {
						return external, fmt.Errorf("%s imports %q, which is neither a file beside it nor a style sheet in js.importmap.json; if it is a package's, run udone tidy", importer, args.Path)
					}
					return api.OnResolveResult{Path: file, Namespace: hostedSheetNamespace}, nil
				}
				if local := path.Join(path.Dir(importer), args.Path); !strings.ContainsAny(args.Path, "?#") && fs.ValidPath(local) && importmap.PlainSheet(app, local) {
					return api.OnResolveResult{Path: filepath.Join(j.appDir, filepath.FromSlash(local))}, nil
				}
			}
			external.Path = rebased(importer, args.Path, appFile)
			return external, nil
		})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: hostedSheetNamespace}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			css, err := j.packageSheet(args.Path)
			if err != nil {
				return api.OnLoadResult{}, err
			}
			contents := string(css)
			return api.OnLoadResult{Contents: &contents, Loader: api.LoaderCSS}, nil
		})
	}}
	result := api.Build(api.BuildOptions{
		EntryPoints:   []string{entry},
		AbsWorkingDir: j.appDir,
		Bundle:        true, Write: false,
		Loader:           map[string]api.Loader{".css": api.LoaderCSS},
		MinifyWhitespace: true, MinifySyntax: true,
		LegalComments: api.LegalCommentsInline,
		Charset:       api.CharsetUTF8,
		LogLevel:      api.LogLevelSilent,
		Plugins:       []api.Plugin{plugin},
		Metafile:      true,
	})
	if len(result.Errors) > 0 {
		e := result.Errors[0]
		if e.PluginName != "" {
			return nil, "", fmt.Errorf("%s", e.Text)
		}
		return nil, "", fmt.Errorf("%s: %s", name, e.Text)
	}
	input := filepath.ToSlash(name) // the entry, as the metafile names it
	if namespace != "" {
		input = namespace + ":" + entry
	}
	if hoisted, err := hoistedImport(result.Metafile, input); err != nil || hoisted != "" {
		return nil, hoisted, err
	}
	return result.OutputFiles[0].Contents, "", nil
}

// hoistedImport gives the first @import that a join, described by its
// metafile, leaves as an @import and must move ahead of the rules of a sheet
// it joined, which comes before it in the cascade: "" if there is none. It
// walks the sheets from entry, the join's entry point, as esbuild orders
// them: each sheet's @imports, depth first, before its own rules.
func hoistedImport(metafile, entry string) (string, error) {
	var meta struct {
		Inputs map[string]struct {
			Imports []struct {
				Path     string
				Kind     string
				External bool
			}
		}
	}
	if err := json.Unmarshal([]byte(metafile), &meta); err != nil {
		return "", fmt.Errorf("%s: %w", entry, err)
	}
	ruled := false // whether the rules of a joined sheet came already
	var walk func(input string, stack []string) string
	walk = func(input string, stack []string) string {
		if slices.Contains(stack, input) {
			return ""
		}
		stack = append(stack, input)
		for _, imp := range meta.Inputs[input].Imports {
			if imp.Kind != "import-rule" {
				continue
			}
			if imp.External {
				if ruled {
					return imp.Path
				}
				continue
			}
			if hoisted := walk(imp.Path, stack); hoisted != "" {
				return hoisted
			}
		}
		ruled = true
		return ""
	}
	return walk(entry, nil), nil
}

// packageSheet reads the package's style sheet file from the package tree
// and checks it against the hash the record gives it.
func (j sheetJoiner) packageSheet(file string) ([]byte, error) {
	treePath, err := importmap.TreePath(file)
	if err != nil {
		return nil, fmt.Errorf("package file %s: %w", file, err)
	}
	css, err := os.ReadFile(filepath.Join(j.pkgDir, filepath.FromSlash(treePath)))
	if err != nil {
		return nil, fmt.Errorf("package file %s: %w", file, err)
	}
	if importmap.Integrity(css) != j.made.Integrity[file] {
		return nil, fmt.Errorf("%s in the cache does not match js.importmap.json; delete %s and build again", file, j.pkgDir)
	}
	return css, nil
}

// packageURLs is css, as Tailwind compiled the sheet written at name, with
// each file of a package that a package's sheet it inlined names by url(),
// such as a font, named where the output has it, as join rebases a url() of
// a package's sheet it joins. The record must have the file, as tidy records
// the files of the packages' sheets that a sheet Tailwind compiles @imports.
func (j sheetJoiner) packageURLs(name string, css []byte) ([]byte, error) {
	return tailwind.PackageURLs(css, func(file string) (string, error) {
		if _, ok := j.made.Integrity[file]; !ok {
			return "", fmt.Errorf("%s: Tailwind inlined a package's sheet that refers to %s, which js.importmap.json does not have; run udone tidy", name, file)
		}
		return relativeURL(path.Dir(name), j.dir+hostedPath(file)), nil
	})
}

// absoluteURL reports whether a style sheet's url names what it names from
// anywhere: a URL with a scheme, as data: or https:, a path from the root,
// or a fragment, as an SVG filter's url(#f).
func absoluteURL(url string) bool {
	return url == "" || strings.HasPrefix(url, "/") || strings.HasPrefix(url, "#") || strings.Contains(url, ":")
}

var (
	// swapDisplay matches the font-display descriptor of an @font-face whose
	// text shows at once in a fallback face and swaps to the face once it has
	// loaded.
	swapDisplay = regexp.MustCompile(`(?i)[{;]\s*font-display\s*:\s*swap\s*[;}]`)
	cssComment  = regexp.MustCompile(`(?s)/\*.*?\*/`)
)

// fontFace is how an @font-face rule starts.
const fontFace = "@font-face"

// splitFaces takes the @font-face rules out of a minified style sheet, so
// that they can load without holding up the page's first paint, and gives
// what is left and the rules, in their order. Comments right before a rule,
// such as a /*! license */, stay and are copied with it.
//
// An @font-face only declares a face: it matches no element and sets no
// property, so the same rules apply whichever sheet holds it. What a later
// declaration changes is when the face can be used, and font-display: swap
// already lets that be any time: the text shows in a fallback face until the
// face has loaded. So the rules are taken out only if each has it and is at
// the top level, not in an @media, @supports or @layer that decides whether or
// how it applies; otherwise faces is empty and rest is css.
func splitFaces(css string) (rest, faces string) {
	var keep, moved strings.Builder
	depth, start, face := 0, 0, -1
	for i := 0; i < len(css); i++ {
		switch c := css[i]; c {
		case '/':
			if strings.HasPrefix(css[i:], "/*") {
				end := strings.Index(css[i+2:], "*/")
				if end < 0 {
					return css, ""
				}
				i += end + 3
			}
		case '"', '\'':
			for i++; i < len(css) && css[i] != c; i++ {
				if css[i] == '\\' {
					i++
				}
			}
		case '\\':
			i++
		case '@':
			if len(css)-i < len(fontFace) || !strings.EqualFold(css[i:i+len(fontFace)], fontFace) {
				continue
			}
			if depth > 0 || strings.TrimSpace(cssComment.ReplaceAllString(css[start:i], "")) != "" {
				return css, ""
			}
			face = i
		case '{':
			depth++
		case ';', '}':
			if c == '}' {
				depth--
			}
			if depth > 0 {
				continue
			}
			if face < 0 {
				keep.WriteString(css[start : i+1])
			} else {
				if !swapDisplay.MatchString(css[face : i+1]) {
					return css, ""
				}
				keep.WriteString(css[start:face])
				moved.WriteString(strings.TrimSpace(css[start:face]) + css[face:i+1])
				face = -1
			}
			start = i + 1
		}
	}
	if moved.Len() == 0 {
		return css, ""
	}
	keep.WriteString(css[start:])
	return keep.String(), moved.String()
}

// minifiedSheet minifies css, the plain style sheet name of the app, as it
// is: its @imports stay @imports.
func minifiedSheet(name string, css []byte) ([]byte, error) {
	minified := api.Transform(string(css), api.TransformOptions{
		Loader: api.LoaderCSS, Sourcefile: name,
		MinifyWhitespace: true, MinifySyntax: true,
	})
	if len(minified.Errors) > 0 {
		return nil, fmt.Errorf("%s: %s", name, minified.Errors[0].Text)
	}
	return minified.Code, nil
}

// localImport resolves the @import of specifier, a local package's sheet by
// the package's name, in the app's sheet importer: the sheet the package
// exports, which join joins in. A CSS module is not.
func (j sheetJoiner) localImport(importer, specifier string) (api.OnResolveResult, error) {
	file, ok, err := localpkg.Resolve(j.locals, specifier)
	if err == nil && !ok {
		err = errors.New("no local package has that name")
	}
	if err == nil && compat.IsCSSModule(file) {
		err = compat.LocalImport(file, false)
	}
	if err != nil {
		return api.OnResolveResult{}, fmt.Errorf("%s imports %q: %w", importer, specifier, err)
	}
	return api.OnResolveResult{Path: file}, nil
}

// localSheet resolves what a sheet of the local package p, which join joins
// in, refers to: its own plain sheets, which it @imports by path, and other
// local packages' by their names. A file it names by url(), as a font, is an
// asset of the package, which udone does not write into the output yet; a
// URL of another origin stays as it is.
func (j sheetJoiner) localSheet(p localpkg.Package, args api.OnResolveArgs) (api.OnResolveResult, error) {
	name, _ := localpkg.Name(j.locals, args.Importer)
	if args.Kind == api.ResolveCSSImportRule && !strings.ContainsAny(args.Path, "?#") {
		if strings.HasPrefix(args.Path, ".") {
			file := filepath.Join(filepath.Dir(args.Importer), filepath.FromSlash(args.Path))
			if q, _, ok := localpkg.Holding(j.locals, file); !ok || q.Name != p.Name {
				return api.OnResolveResult{}, fmt.Errorf("%s @imports %q, which is outside its package: import another package's sheet by its name", name, args.Path)
			}
			if err := compat.LocalImport(file, false); err != nil && compat.IsCSSModule(file) {
				return api.OnResolveResult{}, fmt.Errorf("%s @imports %q: %w", name, args.Path, err)
			}
			return api.OnResolveResult{Path: file}, nil
		}
		if file, ok, err := localpkg.Resolve(j.locals, args.Path); ok {
			if err == nil && compat.IsCSSModule(file) {
				err = compat.LocalImport(file, false)
			}
			if err != nil {
				return api.OnResolveResult{}, fmt.Errorf("%s @imports %q: %w", name, args.Path, err)
			}
			return api.OnResolveResult{Path: file}, nil
		}
	}
	return api.OnResolveResult{}, fmt.Errorf("%s refers to %q: %w", name, args.Path, compat.ErrLocalAsset)
}
