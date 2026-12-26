import { useEffect, useState } from "react";

type Book = { id: number; title: string; author: string };

export default function App() {
  const id = location.pathname.match(/^\/books\/([^/]+)$/)?.[1];
  return (
    <main>
      <h1>Books</h1>
      {id ? <BookPage id={id} /> : <BookList />}
    </main>
  );
}

function BookList() {
  const books = useApi<Book[]>("/api/books");
  if (!books) return <p>Loading…</p>;
  return (
    <ul>
      {books.map((book) => (
        <li key={book.id}>
          <a href={`/books/${book.id}`}>{book.title}</a>
        </li>
      ))}
    </ul>
  );
}

function BookPage({ id }: { id: string }) {
  const book = useApi<Book>(`/api/books/${id}`);
  if (book === undefined) return <p>Loading…</p>;
  return (
    <>
      <p>{book ? `${book.title}, by ${book.author}` : "There is no such book."}</p>
      <a href="/">All books</a>
    </>
  );
}

// useApi is undefined until the server has answered, and null if it has no
// such thing.
function useApi<T>(path: string) {
  const [data, setData] = useState<T | null>();
  useEffect(() => {
    fetch(path)
      .then((response) => (response.ok ? response.json() : null))
      .then(setData);
  }, [path]);
  return data;
}
