import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import Counter from "./Counter.tsx";

const files = Object.keys(import.meta.glob("./*.tsx", { eager: true }));

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <Counter title={import.meta.env.MODE} items={files} />
  </StrictMode>,
);
