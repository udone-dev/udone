import { lazy, Suspense, useEffect, useLayoutEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import "./style.css";

const Lazy = lazy(() => import("./Lazy.tsx"));
const Big = lazy(() => import("./Big.tsx")); // made by same.sh: enough code for a chunk of its own

// Data the build has a file for, and data only a backend has, by fetch and XHR.
function Data() {
  const [file, setFile] = useState("waiting for the file");
  const [api, setApi] = useState("waiting for the API");
  const [xhr, setXhr] = useState("waiting for the XHR");
  useEffect(() => {
    fetch(new URL("./items.json", import.meta.url)).then((r) => r.json()).then((items) => setFile(items[0].name));
    fetch("/api/items").then((r) => setApi("the API answered " + r.status));
    const x = new XMLHttpRequest();
    x.onloadend = () => setXhr("the XHR ended " + x.status);
    x.open("GET", "/api/xhr");
    x.send();
  }, []);
  return <ul><li>{file}</li><li>{api}</li><li>{xhr}</li></ul>;
}

// What an app measures as it draws.
function Measure() {
  const box = useRef<HTMLDivElement>(null);
  const [m, setM] = useState<Record<string, unknown>>({});
  const [observed, setObserved] = useState("nothing");
  const [seen, setSeen] = useState("nothing");
  useLayoutEffect(() => {
    const el = box.current!;
    const r = el.getBoundingClientRect();
    const span = el.firstElementChild!.getBoundingClientRect();
    setM({
      rect: [r.x, r.y, r.width, r.height], text: span.width > 0, offset: [el.offsetWidth, el.offsetHeight],
      client: el.clientWidth, inner: [innerWidth, innerHeight], computed: getComputedStyle(el).width,
      wide: matchMedia("(min-width: 600px)").matches, dark: matchMedia("(prefers-color-scheme: dark)").matches, dpr: devicePixelRatio,
    });
    const ro = new ResizeObserver(([e]) => setObserved(`${e.contentRect.width}x${e.contentRect.height}`));
    ro.observe(el);
    const io = new IntersectionObserver(([e]) => setSeen(String(e.isIntersecting)));
    io.observe(el);
    return () => { ro.disconnect(); io.disconnect(); };
  }, []);
  return (
    <>
      <div ref={box} className="box"><span>some text</span></div>
      <dl>{Object.entries(m).map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{JSON.stringify(v)}</dd></div>)}</dl>
      <p>ResizeObserver: {observed}</p><p>IntersectionObserver: {seen}</p>
    </>
  );
}

// What an app reads of the browser, and what the browser writes as HTML.
function Env() {
  const [prerendering] = useState(() => String((document as unknown as { prerendering: boolean }).prerendering));
  return (
    <ul>
      <li>prerendering {prerendering}</li><li>language {navigator.language}</li>
      <li>{new Intl.NumberFormat("de-DE", { style: "currency", currency: "EUR" }).format(1234.5)}</li>
      <li>{new Date(0).toLocaleDateString("ja-JP", { dateStyle: "full", timeZone: "Asia/Tokyo" })}</li>
      <li style={{ color: "#ff0000", marginTop: 4, transform: "translate(1px, 2px)" }}>styled</li>
      <li><svg viewBox="0 0 10 10"><path d="M0 0L10 10" strokeWidth={2} /></svg></li>
      <li dangerouslySetInnerHTML={{ __html: "<b>a &amp; b</b>&nbsp;<br>&lt;" }} />
      <li><input defaultValue="v" disabled /><textarea defaultValue="t" /></li>
    </ul>
  );
}

function Late() {
  const [text, setText] = useState("early");
  useEffect(() => { const t = setTimeout(() => setText("after 100 ms"), 100); return () => clearTimeout(t); }, []);
  useEffect(() => { document.title = "Late"; }, []);
  return <><p>{text}</p><Suspense fallback={<p>loading</p>}><Lazy /></Suspense></>;
}

function Chunk() {
  return <Suspense fallback={<p>loading</p>}><Big /></Suspense>;
}

const pages: Record<string, () => React.ReactNode> = { "/data": Data, "/measure": Measure, "/env": Env, "/late": Late, "/chunk": Chunk };
const Page = pages[location.pathname] ?? (() => <h1>Probe</h1>);
createRoot(document.getElementById("root")!).render(
  <><nav>{Object.keys(pages).map((p) => <a key={p} href={p}>{p}</a>)}</nav><Page /></>,
);
