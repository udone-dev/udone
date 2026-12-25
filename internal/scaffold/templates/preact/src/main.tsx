import { render } from "preact";
import Counter from "#/Counter.tsx";

render(<Counter title="udone + Preact" items={["a", "b"]} />, document.getElementById("root")!);
