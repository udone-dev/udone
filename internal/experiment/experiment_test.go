package experiment

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWarnings(t *testing.T) {
	const prerender = `udone.experiments: "prerender" is no experiment since udone 0.8.0: remove it; build prerenders by default now, and "prerender" in "udone" has it fail if a page does not render: true, or a list of pages to add to those the app's links reach`
	const prerendr = `udone.experiments: "prerendr" is not an experiment of this udone, which has none`
	tests := map[string]struct {
		names    []string
		expected []string
	}{
		"none":          {},
		"for every app": {names: []string{"packages"}, expected: []string{`udone.experiments: "packages" is no experiment since udone 0.6.0, which does it for every app: remove it`}},
		"a setting now": {names: []string{"prerender"}, expected: []string{prerender}},
		"unknown":       {names: []string{"prerendr"}, expected: []string{prerendr}},
		"more than one": {names: []string{"prerender", "prerendr"}, expected: []string{prerender, prerendr}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.expected, Warnings(tt.names))
		})
	}
}
