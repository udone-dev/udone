// Package testapi is the module tests import to be run by udone test, with
// its types, and the messages its harness sends udone test about a test file.
// The harness of udone run, which runs one module, sends the same messages.
package testapi

import _ "embed"

// Specifier is what a test imports the API by. With a scheme it is no
// package name: tidy does not look for it on npm, and dev does not take it
// for a package it lacks. The import map of udone test points it at JS.
const Specifier = "udone:test"

// Path is where the module is below udone's own files: dev serves it at
// /@udone/test.js.
const Path = "test.js"

// JS is the module: test, as Deno.test, and the harness's runFile.
//
//go:embed test.js
var JS []byte

// Types declares the module for the type checker.
//
//go:embed test.d.ts
var Types string

// RunPath is where the harness of udone run is below udone's own files.
const RunPath = "run.js"

// RunJS is the harness of udone run: runModule.
//
//go:embed run.js
var RunJS []byte

// Event is what the harness says of a test file as its tests run.
type Event struct {
	// Type is start, pass, fail or ignore for a test or a step; console for
	// what the page logs; uncaught for an error no test caught; load when the
	// file does not load; run when the page cannot read -run's pattern; only
	// when a test has only; timers when the tests have ended but timers they
	// started have not; done when every test has ended. udone test adds open
	// when the page connects, and closed when it goes, before done or after.
	// Of udone run's module: fail when it throws, file for each file it
	// exports, with Name and Text, and result for its default export, with
	// Text; console, uncaught and done as for a test file.
	Type string `json:"type"`
	// Name is the test's, and a step's below it after a slash, as Go names
	// subtests.
	Name  string  `json:"name,omitempty"`
	Ms    float64 `json:"ms,omitempty"`
	Error *Error  `json:"error,omitempty"`
	Level string  `json:"level,omitempty"` // of console: log, info, warn, error, debug
	Text  string  `json:"text,omitempty"`  // of console
	Count int     `json:"count,omitempty"` // of timers: how many
}

// Error is an error a test threw, or an uncaught one.
type Error struct {
	Message string `json:"message"`
	Stack   string `json:"stack,omitempty"` // as the browser wrote it, the message first
}
