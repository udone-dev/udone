// PROTOTYPE
import { useEffect, useState } from "preact/hooks";

type Book = { id: number; title: string; status: string; tags: string[] };
const get = <T,>(path: string): Promise<T> => fetch(path).then((r) => r.json());
const id = location.pathname.split("/")[2];

export default function App() {
  const [book, setBook] = useState<Book>();
  useEffect(() => { get<Book>(`/api/books/${id}`).then(setBook); }, []);
  if (!book) return <main><p>Loading…</p></main>;
  return (
    <main>
      <article>
        <h2>{book.title}</h2>
        {book.status === "lent" ? <i>Lent out</i> : <b>On the shelf</b>}
        <ul>{book.tags.map((t) => <li key={t}>{t}</li>)}</ul>
      </article>
    </main>
  );
}
