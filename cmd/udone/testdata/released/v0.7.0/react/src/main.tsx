import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import Counter from "./Counter.tsx";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <Counter title="udone + React" items={["a", "b"]} />
  </StrictMode>,
);
