package main

import (
	"encoding/json"
	"fmt"

	"golang.org/x/mod/semver"
)

// majorMinor is version, a release's such as 0.9.0, without its patch, as an
// app states it: 0.9. It is empty for a build that has no version. A release
// candidate of 0.9.0 is a 0.9 too.
func majorMinor(version string) string {
	v := semver.MajorMinor("v" + version)
	if v == "" {
		return ""
	}
	return v[1:]
}

// checkAppVersion returns an error if the app whose package.json is content
// needs a newer udone than running, by its udone.version. A running udone
// with no version, built from source, is taken for the newest. It reads
// nothing else of package.json, whose form a newer udone may have changed.
func checkAppVersion(content []byte, running string) error {
	var m struct {
		Udone struct {
			Version json.RawMessage `json:"version"`
		} `json:"udone"`
	}
	if err := json.Unmarshal(content, &m); err != nil {
		return fmt.Errorf("package.json: %w", err)
	}
	if m.Udone.Version == nil {
		return nil
	}
	var needs string
	if err := json.Unmarshal(m.Udone.Version, &needs); err != nil || needs == "" || majorMinor(needs) != needs {
		return fmt.Errorf(`package.json: udone.version is %s: write the oldest udone the app works with as major.minor, such as "0.9"`, m.Udone.Version)
	}
	if have := majorMinor(running); have != "" && semver.Compare("v"+have, "v"+needs) < 0 {
		return fmt.Errorf("the app needs udone %s or later, by udone.version in package.json, and this is udone %s: run udone upgrade", needs, running)
	}
	return nil
}
