package build

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

// esbuildMeta is esbuild's metafile, as its bundle analyzer reads it: the
// modules each build read, and the files it made with the bytes each module
// takes in them.
type esbuildMeta struct {
	Inputs  map[string]json.RawMessage `json:"inputs"`
	Outputs map[string]json.RawMessage `json:"outputs"`
}

// metafile joins the metafiles of the builds that made b's files into one,
// with each output named by the file written, relative to the output
// directory, as src/index.1a2b3c4d.js. A module that several builds read is
// in its inputs once. The bytes are those esbuild made, before the bundle's
// package imports are shared and its URLs made relative.
func (b *bundled) metafile() ([]byte, error) {
	joined := esbuildMeta{Inputs: map[string]json.RawMessage{}, Outputs: map[string]json.RawMessage{}}
	for _, file := range slices.Sorted(maps.Keys(b.metas)) {
		var meta esbuildMeta
		if err := json.Unmarshal([]byte(strings.ReplaceAll(b.metas[file], packageMark, "")), &meta); err != nil {
			return nil, fmt.Errorf("read esbuild's metafile of %s: %w", file, err)
		}
		if len(meta.Outputs) != 1 {
			return nil, fmt.Errorf("esbuild's metafile of %s has %d outputs, not one", file, len(meta.Outputs))
		}
		for _, output := range meta.Outputs {
			joined.Outputs[file] = output
		}
		for name, input := range meta.Inputs {
			if _, ok := joined.Inputs[name]; !ok {
				joined.Inputs[name] = input
			}
		}
	}
	return json.Marshal(joined)
}

// writeMetafile writes b's metafile to the file named.
func (b *bundled) writeMetafile(name string) error {
	meta, err := b.metafile()
	if err != nil {
		return err
	}
	if err := os.WriteFile(name, meta, 0o644); err != nil {
		return fmt.Errorf("write the metafile: %w", err)
	}
	return nil
}
