import { render } from "@solidjs/web";
import Counter from "./Counter.tsx";

render(
  () => <Counter title="udone: no bundle" items={["a", "b"]} />,
  document.getElementById("root")!,
);
