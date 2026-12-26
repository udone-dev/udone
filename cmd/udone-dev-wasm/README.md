# udone dev in a browser

The dev server, unchanged, in a Web Worker: a page gives it an app's files and
shows the app, at its own paths, in a frame. An edit reaches the frame as it does
from `udone dev`. Nothing is served but the files below. UdoneCMS shows a site
this way while its content is written.

```js
import { startDev } from "/@udone-host/host.js";

const dev = await startDev(files, console.error); // { "package.json": Uint8Array, … }
document.querySelector("iframe").src = "/news/";
dev.write("src/content/news/a.md", bytes); // null removes it
dev.stop(); // before another app
```

The page has to be below `/@udone-host/`, on an origin of its own: the app's
scripts run on it, and the service worker answers for every other path. One such
page can be open at a time.

Beside the page go `host.js`, `worker.js` and `files.js`, and at the root of the
origin `udone-sw.js`. The rest is made here:

```sh
out=/path/to/@udone-host
GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o $out/dev.wasm ./cmd/udone-dev-wasm
go run ./internal/wasm/forbrowser $out/solid.wasm
cp web/src/play/wasm/solid.js "$(go env GOROOT)/lib/wasm/wasm_exec.js" $out/
```

The app needs its `js.lock` and `js.importmap.json` up to date, and its packages
load from the CDN, which has only npm's. The `tailwind` plugin, local packages
outside the app and `udone.proxy` do not work.
