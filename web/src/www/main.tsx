import { render } from "@solidjs/web";
import App from "./App.tsx";

const root = document.getElementById("root");
if (!root) throw new Error("index.html has no #root element");

// index.html holds a plain version of the page until the app is here.
root.replaceChildren();
render(() => <App />, root);
