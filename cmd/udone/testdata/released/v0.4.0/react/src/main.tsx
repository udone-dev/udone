import "./style.css";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import Counter from "./Counter";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <Counter title={import.meta.env.MODE} items={["a", "b"]} />
  </StrictMode>,
);
