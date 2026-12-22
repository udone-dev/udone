package check

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/foalk-inc/udone/internal/baseline"
	"github.com/foalk-inc/udone/internal/site"

	"github.com/foalk-inc/udone/internal/tsgo/lsp/lsproto"
)

// documents answers for the documents of the app that TypeScript does not
// read, its style sheets and index.html, in place of TypeScript's language
// server: it keeps their text as the editor sends it, and a hover over a
// feature of CSS or HTML in one shows its Baseline, as one over a method of
// the DOM does.
type documents struct {
	app      string // with slashes
	features *baseline.Data
	// tailwind reports whether the sheet of a name relative to the app is
	// Tailwind's to compile, whose own at-rules are no use of CSS.
	tailwind func(name string) bool
	// requirements are the earliest version of each browser that runs the
	// whole app, as check -browsers finds them.
	requirements func(context.Context) ([]baseline.Requirement, error)

	mu   sync.Mutex
	text map[lsproto.DocumentUri]string
}

// handle is the server's document option: it takes what is about one of
// the documents, and leaves everything else to TypeScript, which also gets
// what it cannot read.
func (d *documents) handle(ctx context.Context, req *lsproto.RequestMessage) (any, bool) {
	ref, err := lsproto.UnmarshalParams[*documentRef](req)
	if err != nil || ref == nil || !d.owns(ref.TextDocument.Uri) {
		return nil, false
	}
	uri := ref.TextDocument.Uri
	d.mu.Lock()
	defer d.mu.Unlock()
	switch req.Method {
	case lsproto.MethodTextDocumentDidOpen:
		params, err := lsproto.UnmarshalParams[*lsproto.DidOpenTextDocumentParams](req)
		if err != nil {
			return nil, false
		}
		d.text[uri] = params.TextDocument.Text
	case lsproto.MethodTextDocumentDidChange:
		params, err := lsproto.UnmarshalParams[*lsproto.DidChangeTextDocumentParams](req)
		if err != nil {
			return nil, false
		}
		for _, change := range params.ContentChanges {
			d.text[uri] = applyChange(d.text[uri], change)
		}
	case lsproto.MethodTextDocumentDidClose:
		delete(d.text, uri)
	case lsproto.MethodTextDocumentHover:
		params, err := lsproto.UnmarshalParams[*lsproto.HoverParams](req)
		if err != nil {
			return nil, false
		}
		return d.hover(ctx, uri, params.Position), true
	case lsproto.MethodTextDocumentCodeLens:
		if _, page := site.Name(relAppPath(d.app, uri.FileName())); d.features == nil || !page {
			return []*lsproto.CodeLens{}, true
		}
		// Apart from the server's loop: it reads the whole app.
		return func() any { return d.browsersLens(ctx) }, true
	case lsproto.MethodTextDocumentDiagnostic:
		// None: TypeScript has none to give for such a document either.
		return lsproto.RelatedFullDocumentDiagnosticReportOrUnchangedDocumentDiagnosticReport{
			FullDocumentDiagnosticReport: &lsproto.RelatedFullDocumentDiagnosticReport{Items: []*lsproto.Diagnostic{}},
		}, true
	}
	return nil, true // what else the editor asks of such a document has no answer
}

// documentRef is the document that the params of a request or a
// notification name, if any.
type documentRef struct {
	TextDocument struct {
		Uri lsproto.DocumentUri `json:"uri"`
	} `json:"textDocument"`
}

// owns reports whether uri is a document that d answers for: a style sheet
// or a page of the app.
func (d *documents) owns(uri lsproto.DocumentUri) bool {
	if !strings.HasPrefix(string(uri), "file:") {
		return false
	}
	switch strings.ToLower(filepath.Ext(uri.FileName())) {
	case ".css", ".html", ".htm":
		return true
	}
	return false
}

// hover is the Baseline of the feature at position in the document at uri,
// as Markdown, or null where there is none, no data, or the editor takes no
// Markdown.
func (d *documents) hover(ctx context.Context, uri lsproto.DocumentUri, position lsproto.Position) lsproto.HoverOrNull {
	caps := lsproto.GetClientCapabilities(ctx)
	if d.features == nil || lsproto.PreferredMarkupKind(caps.TextDocument.Hover.ContentFormat) != lsproto.MarkupKindMarkdown {
		return lsproto.HoverOrNull{}
	}
	text, ok := d.text[uri]
	if !ok {
		return lsproto.HoverOrNull{}
	}
	name := relAppPath(d.app, uri.FileName())
	var uses []baseline.Use
	if strings.HasSuffix(strings.ToLower(name), ".css") {
		uses = d.features.CSSUses(name, []byte(text), d.tailwind(name))
	} else {
		uses = d.features.HTMLUses(name, []byte(text))
	}
	pos := offset(text, int(position.Line), int(position.Character))
	for _, u := range uses {
		start := offset(text, u.Line-1, u.Col-1)
		end := nameEnd(text, start)
		if start <= pos && pos <= end {
			return lsproto.HoverOrNull{Hover: &lsproto.Hover{
				Contents: lsproto.MarkupContentOrStringOrMarkedStringWithLanguageOrMarkedStrings{
					MarkupContent: &lsproto.MarkupContent{Kind: lsproto.MarkupKindMarkdown, Value: d.features.Hover(u.Status)},
				},
			}}
		}
	}
	return lsproto.HoverOrNull{}
}

// browsersLens is a code lens at the top of the app's page that says which
// browsers run the app, such as "Runs in Chrome 111, Edge 111, Firefox 128,
// Safari 16.4", or why it cannot say. It has no command, so an editor shows
// it as text alone.
func (d *documents) browsersLens(ctx context.Context) []*lsproto.CodeLens {
	return []*lsproto.CodeLens{{Command: &lsproto.Command{Title: d.browsersTitle(ctx)}}}
}

// browsersTitle is the text of browsersLens.
func (d *documents) browsersTitle(ctx context.Context) string {
	reqs, err := d.requirements(ctx)
	if err != nil {
		return "Browsers unknown: " + err.Error()
	}
	return baseline.RunsIn(reqs)
}

// nameEnd is where the name of a feature of CSS that starts at start in text
// ends: an at-rule's, such as @starting-style, a pseudo-class's, such as
// :has, a property's or keyword's, or a dimension's, such as 0.25turn.
func nameEnd(text string, start int) int {
	end := start
	for end < len(text) && (text[end] == '@' || text[end] == ':') {
		end++
	}
	for end < len(text) && (isNameByte(text[end]) || text[end] == '.') {
		end++
	}
	return end
}

// offset is the byte offset in text of line and character, both from 0,
// with character in UTF-16 units, as editors count; past the end of a line,
// it is the line's end.
func offset(text string, line, character int) int {
	i := 0
	for ; line > 0; line-- {
		next := strings.IndexByte(text[i:], '\n')
		if next < 0 {
			return len(text)
		}
		i += next + 1
	}
	for character > 0 && i < len(text) && text[i] != '\n' {
		r, size := utf8.DecodeRuneInString(text[i:])
		character--
		if r >= 0x10000 {
			character-- // two UTF-16 units
		}
		i += size
	}
	return i
}

// applyChange is text with change, a range of it replaced or the whole of it.
func applyChange(text string, change lsproto.TextDocumentContentChangePartialOrWholeDocument) string {
	if change.WholeDocument != nil {
		return change.WholeDocument.Text
	}
	if change.Partial == nil {
		return text
	}
	r := change.Partial.Range
	start := offset(text, int(r.Start.Line), int(r.Start.Character))
	end := offset(text, int(r.End.Line), int(r.End.Character))
	if end < start {
		end = start
	}
	return text[:start] + change.Partial.Text + text[end:]
}
