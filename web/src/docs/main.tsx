import { render } from "@solidjs/web";
import App from "./App.tsx";
import { loadLatestRelease } from "./release.ts";

const root = document.getElementById("root");
if (!root) throw new Error("index.html has no #root element");

loadLatestRelease();
render(() => <App />, root);
