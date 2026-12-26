package npm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// OtherLock reads the lock that npm or pnpm left in appDir, as js.lock with
// its versions only: resolving from it keeps those that fit, so that an app
// moved to udone gets the packages it had. file is the lock's name, or empty
// if there is none.
func OtherLock(appDir string) (lock []byte, file string, err error) {
	for _, other := range []struct {
		name string
		read func([]byte) (map[string]string, error)
	}{{"package-lock.json", npmVersions}, {"pnpm-lock.yaml", pnpmVersions}} {
		content, err := os.ReadFile(filepath.Join(appDir, other.name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		versions, err := other.read(content)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", other.name, err)
		}
		// udone runs Tailwind's executable instead, and before 4.2.3 that finds no
		// package's style sheet.
		delete(versions, "tailwindcss")
		locked := lockFile{Version: "5", NPM: map[string]lockPackage{}}
		for name, version := range versions {
			locked.NPM[name+"@"+version] = lockPackage{}
		}
		lock, err := json.Marshal(locked)
		return lock, other.name, err
	}
	return nil, "", nil
}

// npmVersions reads package-lock.json: of a name with several versions, the
// one that the app itself imports.
func npmVersions(content []byte) (map[string]string, error) {
	var file struct {
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(content, &file); err != nil {
		return nil, err
	}
	versions := map[string]string{}
	for path, p := range file.Packages {
		name, ok := strings.CutPrefix(path, "node_modules/")
		if ok && !strings.Contains(name, "/node_modules/") && lockVersion.MatchString(p.Version) {
			versions[name] = p.Version
		}
	}
	return versions, nil
}

// pnpmPackage matches a package in the packages of pnpm-lock.yaml, such as
// "  '@scope/name@1.2.3':".
var pnpmPackage = regexp.MustCompile(`^  '?(@?[^@'\s]+)@([^'():\s]+)'?:$`)

// pnpmVersions reads pnpm-lock.yaml, whose lines pnpm always writes alike: of
// a name with several versions, the newest.
func pnpmVersions(content []byte) (map[string]string, error) {
	versions := map[string]string{}
	inPackages := false
	for line := range strings.Lines(string(content)) {
		line = strings.TrimRight(line, "\r\n")
		if line != "" && line[0] != ' ' {
			inPackages = line == "packages:"
			continue
		}
		m := pnpmPackage.FindStringSubmatch(line)
		if !inPackages || m == nil || !lockVersion.MatchString(m[2]) {
			continue
		}
		v, ok := parseRelease(m[2])
		if last, seen := parseRelease(versions[m[1]]); ok && (!seen || v.compare(last) > 0) {
			versions[m[1]] = m[2]
		}
	}
	return versions, nil
}
