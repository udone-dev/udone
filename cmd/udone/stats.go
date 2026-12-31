package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/foalk-inc/udone/internal/files"
)

// statsURL is where udone sends a month's totals, once the user agrees.
// The receiver is not live yet.
const statsURL = "https://udone.dev/stats"

// statsTimeout bounds a send: udone has finished its command and only waits
// for this.
const statsTimeout = 3 * time.Second

// countedCommands are those whose runs udone counts. version, stats, upgrade
// and env are not: editors and udonels run env all the time.
var countedCommands = []string{"new", "dev", "build", "check", "fmt", "test", "shot", "tidy"}

// The modes of udone stats.
const (
	statsAsk = "ask" // count, and ask once a month whether to send last month's totals
	statsOn  = "on"  // count, and send last month's totals without asking
	statsOff = "off" // count nothing, ask nothing, send nothing
)

// monthTotals is all udone counts of a month, and exactly what it sends.
type monthTotals struct {
	Month    string              `json:"month"`
	Version  string              `json:"version"`
	OS       string              `json:"os"`
	Arch     string              `json:"arch"`
	Commands map[string]outcomes `json:"commands"`
}

// outcomes counts the runs of one command by how they ended.
type outcomes struct {
	OK     int `json:"ok"`
	Failed int `json:"failed"`
}

// stats counts udone's commands a month at a time, on this machine, and
// sends a finished month's totals only as its mode allows.
type stats struct {
	dir         string    // the mode and each month's totals; "" for nowhere
	now         time.Time // the month counted is that of now
	interactive bool      // the user can be asked: stdin and stderr are terminals, and CI is unset
	in          io.Reader // the answer to the question
	out         io.Writer // the question, and what sending failed of
	url         string
}

// newStats is the stats of this machine, in udone's directory of the user's
// configuration: not in the cache, which -cache moves and people clear.
func newStats() stats {
	s := stats{
		now:         time.Now(),
		interactive: isTerminal(os.Stdin) && isTerminal(os.Stderr) && os.Getenv("CI") == "",
		in:          os.Stdin,
		out:         os.Stderr,
		url:         statsURL,
	}
	if dir, err := os.UserConfigDir(); err == nil {
		s.dir = filepath.Join(dir, "udone", "stats")
	}
	return s
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// mode is the mode the user chose, ask if none.
func (s stats) mode() string {
	content, err := os.ReadFile(filepath.Join(s.dir, "mode"))
	if err != nil {
		return statsAsk
	}
	if m := strings.TrimSpace(string(content)); m == statsOn || m == statsOff {
		return m
	}
	return statsAsk
}

// setMode records mode. Off also deletes what was counted.
func (s stats) setMode(mode string) error {
	if s.dir == "" {
		return errors.New("no directory for the user's configuration")
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	if _, err := files.Replace(filepath.Join(s.dir, "mode"), []byte(mode+"\n")); err != nil {
		return err
	}
	if mode != statsOff {
		return nil
	}
	for _, month := range s.months() {
		if err := os.Remove(s.monthFile(month)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (s stats) monthFile(month string) string {
	return filepath.Join(s.dir, month+".json")
}

// months are the months with totals, oldest first.
func (s stats) months() []string {
	names, err := filepath.Glob(filepath.Join(s.dir, "[0-9][0-9][0-9][0-9]-[0-9][0-9].json"))
	if err != nil {
		return nil // not actionable: the pattern is well formed
	}
	months := make([]string, 0, len(names))
	for _, name := range names {
		months = append(months, strings.TrimSuffix(filepath.Base(name), ".json"))
	}
	slices.Sort(months)
	return months
}

// totals reads the totals of month, or a new count if there are none or they
// do not parse.
func (s stats) totals(month string) monthTotals {
	t := monthTotals{Month: month}
	if content, err := os.ReadFile(s.monthFile(month)); err == nil {
		if json.Unmarshal(content, &t) != nil {
			t = monthTotals{Month: month}
		}
	}
	t.Month = month // the file's name says, whatever it holds
	if t.Commands == nil {
		t.Commands = map[string]outcomes{}
	}
	return t
}

// count adds a run of command this month, and reports whether command is one
// counted, as the mode lets it be. It never fails the command: what it cannot
// read or write, it leaves uncounted.
func (s stats) count(command string, ok bool) bool {
	if s.dir == "" || s.mode() == statsOff || !slices.Contains(countedCommands, command) {
		return false
	}
	month := s.now.Format("2006-01")
	t := s.totals(month)
	t.Version, t.OS, t.Arch = version, runtime.GOOS, runtime.GOARCH
	o := t.Commands[command]
	if ok {
		o.OK++
	} else {
		o.Failed++
	}
	t.Commands[command] = o
	content, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return true // not actionable: the totals always marshal
	}
	if os.MkdirAll(s.dir, 0o755) != nil {
		return true // not actionable: counting never fails a command
	}
	_, _ = files.Replace(s.monthFile(month), append(content, '\n')) // not actionable: counting never fails a command
	return true
}

// finished are the months before this one with totals not yet sent.
func (s stats) finished() []string {
	current := s.now.Format("2006-01")
	return slices.DeleteFunc(s.months(), func(m string) bool { return m >= current })
}

// offer sends the totals of each finished month as the mode says: in ask, it
// asks first, and only when the user can answer.
func (s stats) offer(ctx context.Context) {
	if s.dir == "" {
		return
	}
	mode := s.mode()
	if mode == statsOff {
		return
	}
	reader := bufio.NewReader(s.in)
	for _, month := range s.finished() {
		if mode == statsOn {
			s.sendMonth(ctx, month)
			continue
		}
		if !s.interactive {
			return // a later run in a terminal asks
		}
		t := s.totals(month)
		content, err := json.MarshalIndent(t, "", "  ")
		if err != nil {
			return // not actionable: the totals always marshal
		}
		_, _ = fmt.Fprintf(s.out, "\nudone counted, on this machine only, how you used it in %s:\n%s\n", month, content)
		_, _ = fmt.Fprint(s.out, "send these? [y]es / [a]lways / [n]o / ne[v]er: ")
		line, err := reader.ReadString('\n')
		if err != nil && line == "" {
			return // no answer: asked again next time
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			s.sendMonth(ctx, month)
		case "a", "always":
			if err := s.setMode(statsOn); err != nil {
				_, _ = fmt.Fprintf(s.out, "udone stats: %v\n", err)
				return
			}
			mode = statsOn
			s.sendMonth(ctx, month)
		case "v", "never":
			if err := s.setMode(statsOff); err != nil {
				_, _ = fmt.Fprintf(s.out, "udone stats: %v\n", err)
			}
			return
		default: // no, or anything else: nothing is sent
			_ = os.Remove(s.monthFile(month)) // not actionable: a month left over is asked about again
		}
	}
}

// sendMonth sends the totals of month and deletes them, or keeps them for the
// next run if that fails, saying so in one line.
func (s stats) sendMonth(ctx context.Context, month string) {
	if err := s.send(ctx, s.totals(month)); err != nil {
		_, _ = fmt.Fprintf(s.out, "udone: could not send the usage statistics of %s, kept for next time: %v\n", month, err)
		return
	}
	_ = os.Remove(s.monthFile(month)) // not actionable: sent; a copy left over is offered again
}

func (s stats) send(ctx context.Context, t monthTotals) error {
	content, err := json.Marshal(t)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, statsTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(content))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }() // not actionable: the status is all that is read
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s: %s", s.url, resp.Status)
	}
	return nil
}

// print says what udone stats shows: the mode, where the totals are, and
// each month's, as they would be sent.
func (s stats) print(w io.Writer) error {
	if s.dir == "" {
		return errors.New("no directory for the user's configuration")
	}
	var b strings.Builder
	mode := s.mode()
	fmt.Fprintf(&b, "mode: %s (%s)\n", mode, map[string]string{
		statsAsk: "count, and ask once a month whether to send last month's totals",
		statsOn:  "count, and send last month's totals at the first command of the next month",
		statsOff: "count nothing, send nothing",
	}[mode])
	fmt.Fprintf(&b, "files: %s\n", s.dir)
	fmt.Fprintf(&b, "sent to: %s, only as the mode says\n", s.url)
	months := s.months()
	if len(months) == 0 {
		b.WriteString("\nnothing counted\n")
	}
	current := s.now.Format("2006-01")
	for _, month := range months {
		content, err := json.MarshalIndent(s.totals(month), "", "  ")
		if err != nil {
			return err
		}
		when := "not sent"
		if month == current {
			when = "this month, so far"
		}
		fmt.Fprintf(&b, "\n%s, %s:\n%s\n", month, when, content)
	}
	b.WriteString("\nudone stats on, off or ask sets the mode.\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// runStats is udone stats: it sets the mode to mode, or prints what there
// is with none.
func runStats(s stats, mode string, w io.Writer) error {
	if mode == "" {
		return s.print(w)
	}
	if err := s.setMode(mode); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "udone stats: %s\n", mode)
	return err
}
