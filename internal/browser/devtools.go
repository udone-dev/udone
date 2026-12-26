package browser

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// startDevTools starts o.Program, or the Chrome or Edge installed on the
// machine, in a window, with DevTools open for each page: chrome-headless-shell has no
// window to open.
func startDevTools(ctx context.Context, o Options) (*Browser, error) {
	if err := hasDisplay(runtime.GOOS, os.Getenv); err != nil {
		return nil, err
	}
	exe := o.Program
	if exe == "" {
		var err error
		if exe, err = findChrome(runtime.GOOS, os.Getenv, exists, exec.LookPath); err != nil {
			return nil, err
		}
	}
	return startBrowser(ctx, exe, append([]string{"--auto-open-devtools-for-tabs"}, o.sandboxArgs()...))
}

// hasDisplay says why a window cannot open on goos, with the environment
// getenv reads, or nil if one can: on Linux and the BSDs, without X11 or
// Wayland, as on CI, none can.
func hasDisplay(goos string, getenv func(string) string) error {
	if goos == "windows" || goos == "darwin" || getenv("DISPLAY") != "" || getenv("WAYLAND_DISPLAY") != "" {
		return nil
	}
	return errors.New("-inspect opens a browser window, and there is no display here (neither DISPLAY nor WAYLAND_DISPLAY is set). " +
		"Run it where there is one, or start a Chromium with --remote-debugging-port and set UDONE_BROWSER to its endpoint: " +
		"udone then prints the DevTools URL of each test page")
}

// findChrome is the Chrome, Chromium or Edge installed on goos, looking in
// the places their installers use, with the environment getenv reads, and
// on PATH, which lookPath searches.
func findChrome(goos string, getenv func(string) string, exists func(string) bool, lookPath func(string) (string, error)) (string, error) {
	var places []string
	switch goos {
	case "windows":
		for _, root := range []string{getenv("ProgramFiles"), getenv("ProgramFiles(x86)"), getenv("LocalAppData")} {
			if root == "" {
				continue
			}
			for _, exe := range []string{`Google\Chrome\Application\chrome.exe`, `Chromium\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`} {
				places = append(places, root+`\`+exe)
			}
		}
	case "darwin":
		for _, app := range []string{"Google Chrome", "Chromium", "Microsoft Edge"} {
			places = append(places, "/Applications/"+app+".app/Contents/MacOS/"+app)
		}
	}
	for _, place := range places {
		if exists(place) {
			return place, nil
		}
	}
	names := []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "microsoft-edge-stable"}
	for _, name := range names {
		if path, err := lookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("-inspect needs Chrome, Chromium or Edge installed, to open in a window with DevTools: " +
		"chrome-headless-shell, which udone downloads, has none. Found none at " + strings.Join(append(places, names...), ", ") +
		". Install one, or set UDONE_BROWSER to the DevTools endpoint of one that runs, and open the DevTools URL udone prints")
}

func exists(name string) bool {
	info, err := os.Stat(name)
	return err == nil && !info.IsDir()
}

// DevToolsURL is where DevTools opens the page: pasted into the address bar
// of a Chrome on the machine where udone runs, it debugs the page.
func (p *Page) DevToolsURL() string {
	host := p.b.cdp.url
	if u, err := url.Parse(host); err == nil {
		host = u.Host
	}
	return "devtools://devtools/bundled/inspector.html?ws=" + host + "/devtools/page/" + p.target
}
