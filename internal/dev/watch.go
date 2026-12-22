package dev

import (
	"context"
	"io/fs"
	"log/slog"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/foalk-inc/udone/internal/compat"
	"github.com/foalk-inc/udone/internal/importmap"
	"github.com/foalk-inc/udone/internal/localpkg"
	"github.com/foalk-inc/udone/internal/site"
	"github.com/foalk-inc/udone/internal/viteenv"
	"github.com/foalk-inc/udone/internal/viteglob"
	"github.com/fsnotify/fsnotify"
)

const (
	// settle is how long a scan waits after the first notification, so that
	// it sees the rest of a save that the file named was looked at too early
	// for, such as the write after a truncate.
	settle = 5 * time.Millisecond
	// pollFast is the interval when notifications cannot be had, or do not
	// arrive.
	pollFast = 100 * time.Millisecond
	// pollSlow still scans with notifications, for file systems that accept
	// a watch but never report (network drives, some container mounts).
	pollSlow = time.Second
)

// sources follows the source files under src/ of an app, its index.html,
// which Tailwind reads for classes too, the env files dev reads for the
// vite-env plugin, and the source files of its local packages. It keeps the
// modification time and size of each, and the directories it has asked the
// system to watch.
type sources struct {
	dir    string             // the app on disk, for the watches
	locals []localpkg.Package // its local packages, for the watches
	fsys   fs.FS              // the same app, as appFS has it, for reading
	log    *slog.Logger

	modified map[string]stamp
	notify   *fsnotify.Watcher // nil: polling only
	watched  map[string]bool   // directories under watch, by slash name
	globs    func() []string   // the patterns of the modules' import.meta.glob calls; nil for none
	failed   bool              // a directory could not be watched in the last scan
	silent   bool              // a scan found a change no notification reported
	warned   bool
	// onEvent, if not nil, is called with the slash name of what each
	// notification names, source or not, and with "" when notifications
	// may have been lost.
	onEvent func(name string)
}

// newSources records the sources of the app in dir, with its local packages,
// as they are now, so that run reports only what changes afterwards. The
// caller closes it.
func newSources(dir string, locals []localpkg.Package, fsys fs.FS, log *slog.Logger) *sources {
	s := &sources{dir: dir, locals: locals, fsys: fsys, log: log, modified: map[string]stamp{}, watched: map[string]bool{}}
	notify, err := fsnotify.NewWatcher()
	if err != nil {
		log.Warn("watch: no file notifications, polling", "err", err)
	} else {
		s.notify = notify
	}
	s.scan(nil)
	return s
}

// Close stops the notifications.
func (s *sources) Close() error {
	if s.notify == nil {
		return nil
	}
	return s.notify.Close()
}

// run calls changed with the slash name of each source that is added or
// modified, until ctx is done. It calls polling whenever it finds that file notifications do not do: none can be had, a directory
// cannot be watched, or a scan finds a change that no notification reported.
func (s *sources) run(ctx context.Context, changed func(name string), polling func()) {
	var events <-chan fsnotify.Event
	var errs <-chan error
	if s.notify != nil {
		events, errs = s.notify.Events, s.notify.Errors
	}
	if s.notify == nil || s.failed {
		polling()
	}
	poll := time.NewTimer(s.interval())
	defer poll.Stop()
	var due <-chan time.Time // a scan awaits the end of a save
	heard := false           // a notification came since the last scan
	for {
		periodic := false
		select {
		case <-ctx.Done():
			return
		case e, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			heard = true
			if s.onEvent != nil {
				s.onEvent(s.name(e.Name))
			}
			if !s.event(e) {
				continue
			}
			s.look(e.Name, changed)
			if due == nil {
				due = time.After(settle)
			}
			continue
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			s.log.Debug("watch", "err", err) // an overflow loses events: scan
			if s.onEvent != nil {
				s.onEvent("")
			}
		case <-due:
		case <-poll.C:
			periodic = true
			// A notification ready as the timer fires is no change it missed:
			// select picks either at random.
			for ready := true; ready; {
				select {
				case e, ok := <-events:
					if !ok {
						events, ready = nil, false
						continue
					}
					heard = true
					if s.onEvent != nil {
						s.onEvent(s.name(e.Name))
					}
					if s.event(e) {
						s.look(e.Name, changed)
					}
				default:
					ready = false
				}
			}
		}
		due = nil
		// A scan between notifications that finds a change found one they
		// did not report.
		missed := false
		s.scan(func(name string) {
			missed = periodic && !heard
			changed(name)
		})
		if missed {
			s.silent = true // for good: they do not arrive here, as on WSL's /mnt/c
		}
		if missed || s.failed {
			polling()
		}
		heard = false
		poll.Reset(s.interval())
	}
}

// notified tells whether notifications report the app's directory and those
// under src/, as far as the last scan could tell.
func (s *sources) notified() bool {
	return s.notify != nil && !s.failed
}

func (s *sources) interval() time.Duration {
	if s.notify == nil || s.failed || s.silent {
		return pollFast
	}
	return pollSlow
}

// event tells whether e may have changed a source.
func (s *sources) event(e fsnotify.Event) bool {
	name := s.name(e.Name)
	if e.Has(fsnotify.Remove) || e.Has(fsnotify.Rename) {
		// A directory that goes loses its watch; one that comes back needs a
		// new one. A directory moved away reports only itself, not those under it.
		for w := range s.watched {
			if w == name || strings.HasPrefix(w, name+"/") {
				delete(s.watched, w)
			}
		}
		if tracked(name) || s.globbed(name) || inSources(name) {
			return true
		}
	}
	// Create may be a new directory, whose files only a scan finds.
	return tracked(name) || s.globbed(name) || e.Has(fsnotify.Create) && (inSources(name) || s.globDir(name))
}

// inSources tells whether the file named name is src, or a local package's
// directory, or below either.
func inSources(name string) bool {
	return name == "src" || strings.HasPrefix(name, "src/") || isLocal(name)
}

// name is the slash name in the app of file, a path on disk, as compat.Name
// gives it, or empty if it has none.
func (s *sources) name(file string) string {
	name, _ := compat.Name(s.dir, s.locals, file)
	return name
}

// tracked tells whether the file named name is a site's page, an env file or a
// source under src or of a local package. The app's directory is watched for those beside src, so
// it reports the other files there too, such as js.importmap.json, which dev
// writes itself.
func tracked(name string) bool {
	return isPage(name) || envFile(name) || (strings.HasPrefix(name, "src/") || isLocal(name)) && source(name)
}

// isPage tells whether name is the page of a site, as index.html.
func isPage(name string) bool {
	_, ok := site.Name(name)
	return ok
}

// envFile tells whether name is one of the env files dev reads.
func envFile(name string) bool {
	return slices.Contains(viteenv.Files("development"), name)
}

// source tells whether a file is one the app is built from. Editors save
// through temporary files, which are not.
func source(name string) bool {
	ext := path.Ext(filepath.ToSlash(name))
	return ext == ".css" || ext == ".js" || ext == ".mjs" || importmap.Compiled(ext)
}

// look calls changed at once if the file a notification names is a source
// that changed, rather than after settle. An empty one is left to the scan:
// it may be half saved, truncated and not yet written.
func (s *sources) look(file string, changed func(name string)) {
	name := s.name(file)
	if !tracked(name) && !s.globbed(name) {
		return
	}
	info, err := fs.Stat(s.fsys, name)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return // gone again, or for the scan
	}
	s.record(name, info, changed)
}

// stamp is what tells that a source changed. The size is in it as well, as
// the rest of a save may come within the same tick of the clock that dates
// files.
type stamp struct {
	modified time.Time
	size     int64
}

// record notes the stamp of a source and calls changed, if not nil, when it
// differs from the last.
func (s *sources) record(name string, info fs.FileInfo, changed func(name string)) {
	last := s.modified[name]
	if info.ModTime().Equal(last.modified) && info.Size() == last.size {
		return
	}
	s.modified[name] = stamp{info.ModTime(), info.Size()}
	if changed != nil {
		changed(name)
	}
}

// scan walks src/, watches any directory not yet watched, and calls changed,
// if not nil, for each site's page, each env file and each source whose stamp
// differs from the last, and for each env file and source that went.
func (s *sources) scan(changed func(name string)) {
	s.failed = false
	s.watch(".")
	names, err := site.Names(s.fsys)
	if err != nil {
		s.log.Debug("watch", "err", err)
	}
	for _, name := range names {
		if info, err := fs.Stat(s.fsys, site.Page(name)); err == nil && !info.IsDir() {
			s.record(site.Page(name), info, changed)
		}
	}
	for _, name := range viteenv.Files("development") {
		if info, err := fs.Stat(s.fsys, name); err == nil && !info.IsDir() {
			s.record(name, info, changed)
		} else if _, ok := s.modified[name]; ok {
			delete(s.modified, name)
			if changed != nil {
				changed(name)
			}
		}
	}
	seen := map[string]bool{}
	roots := []string{"src"}
	for _, p := range s.locals {
		roots = append(roots, localpkg.Prefix+p.Name)
	}
	for _, root := range roots {
		s.walk(root, seen, changed)
	}
	s.scanGlobs(seen, changed)
	for name := range s.modified {
		if (inSources(name) || s.globbed(name)) && !seen[name] {
			delete(s.modified, name)
			if changed != nil {
				changed(name)
			}
		}
	}
}

// walk is scan of the sources below root, src or a local package's
// directory: it adds the name of each to seen.
func (s *sources) walk(root string, seen map[string]bool, changed func(name string)) {
	err := fs.WalkDir(s.fsys, root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			s.log.Debug("watch", "err", err)
			return nil
		}
		if name != root && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			s.watch(name)
			return nil
		}
		if !source(name) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			s.log.Debug("watch", "err", err)
			return nil
		}
		seen[name] = true
		s.record(name, info, changed)
		return nil
	})
	if err != nil {
		s.log.Debug("watch", "err", err) // editors briefly rename files
	}
}

// globbed tells whether a module's import.meta.glob matches the file named name.
func (s *sources) globbed(name string) bool {
	return s.globs != nil && viteglob.Matches(s.globs(), name)
}

// globDir tells whether name is a directory where a glob's walk starts, or
// below one, where files the glob matches may come.
func (s *sources) globDir(name string) bool {
	if s.globs == nil {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if viteglob.Skipped(seg) {
			return false
		}
	}
	for _, d := range viteglob.Roots(s.globs()) {
		if d == "." || name == d || strings.HasPrefix(name, d+"/") {
			return true
		}
	}
	return false
}

// scanGlobs records the files the modules' globs match, wherever they are in
// the app, adds them to seen, and watches the directories their walks start in.
func (s *sources) scanGlobs(seen map[string]bool, changed func(name string)) {
	if s.globs == nil {
		return
	}
	patterns := s.globs()
	files, err := viteglob.Match(s.fsys, patterns)
	if err != nil {
		s.log.Debug("watch", "err", err)
		return
	}
	for _, d := range viteglob.Roots(patterns) {
		_ = fs.WalkDir(s.fsys, d, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.IsDir() {
				return nil // not actionable: a directory that cannot be read has nothing to watch
			}
			if name != d && viteglob.Skipped(entry.Name()) {
				return fs.SkipDir // as the globs never match there: no watches on node_modules or .git
			}
			s.watch(name)
			return nil
		})
	}
	for _, name := range files {
		info, err := fs.Stat(s.fsys, name)
		if err != nil {
			continue
		}
		seen[name] = true
		s.record(name, info, changed)
	}
}

func (s *sources) watch(name string) {
	if s.notify == nil || s.watched[name] {
		return
	}
	if err := s.notify.Add(compat.File(s.dir, s.locals, name)); err != nil {
		if !s.warned {
			s.log.Warn("watch: no file notifications here, polling", "dir", name, "err", err)
		}
		s.failed, s.warned = true, true
		return
	}
	s.watched[name] = true
}
