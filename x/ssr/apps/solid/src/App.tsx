// PROTOTYPE
import { createMemo, For, Loading, Show } from "solid-js";

type Book = { id: number; title: string; status: string; tags: string[] };
const get = <T,>(path: string): Promise<T> => fetch(path).then((r) => r.json());
const id = location.pathname.split("/")[2];

export default function App() {
  return <main><Loading fallback={<p>Loading…</p>}><BookPage /></Loading></main>;
}

function BookPage() {
  const book = createMemo(() => get<Book>(`/api/books/${id}`));
  return (
    <article>
      <h2>{book().title}</h2>
      <Show when={book().status === "lent"} fallback={<b>On the shelf</b>}><i>Lent out</i></Show>
      <ul><For each={book().tags}>{(t) => <li>{t}</li>}</For></ul>
    </article>
  );
}
