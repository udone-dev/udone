package browser

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Console reads a page's Runtime.consoleAPICalled event: the kind of call,
// "error" for console.error and "warning" for console.warn, and what it was
// given, an object as the browser describes it, an Error with its stack. Both
// are empty for what is no such event.
func Console(params json.RawMessage) (kind, text string) {
	var e struct {
		Type string `json:"type"`
		Args []struct {
			Value       json.RawMessage `json:"value"`
			Description string          `json:"description"`
		} `json:"args"`
	}
	if json.Unmarshal(params, &e) != nil {
		return "", ""
	}
	var words []string
	for _, arg := range e.Args {
		word := arg.Description
		if len(arg.Value) > 0 && json.Unmarshal(arg.Value, &word) != nil {
			word = string(arg.Value) // a number, say
		}
		words = append(words, word)
	}
	if len(words) > 0 {
		rest := words[1:]
		format := consoleFormat.ReplaceAllStringFunc(words[0], func(at string) string {
			if at == "%%" {
				return "%"
			}
			if len(rest) == 0 {
				return at
			}
			word := rest[0]
			rest = rest[1:]
			if at == "%c" {
				return "" // a style
			}
			return word
		})
		words = append([]string{format}, rest...)
	}
	return e.Type, strings.Join(words, " ")
}

// consoleFormat matches what the console puts the next value in place of.
var consoleFormat = regexp.MustCompile(`%[sdifoOc%]`)
