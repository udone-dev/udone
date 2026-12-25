import { render } from "@solidjs/web";
import Counter from "#/Counter.tsx";

render(
  () => <Counter title="udone" items={["a", "b"]} />,
  document.getElementById("root")!,
);
