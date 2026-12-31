// PROTOTYPE: pages from easy to hard for a template made of a browser's render.
import { useEffect, useState } from "react";

type Book = { id: number; title: string; author: string };

export default function App() {
  const [, kind, id] = location.pathname.split("/");
  return (
    <main>
      <h1>Books</h1>
      {kind === "books" ? <BookPage id={id!} />
        : kind === "shop" ? <ShopPage id={id!} />
        : kind === "price" ? <PricePage id={id!} />
        : kind === "orders" ? <OrderPage id={id!} />
        : kind === "hard" ? <HardPage id={id!} />
        : kind === "sorted" ? <SortedPage id={id!} />
        : kind === "theme" ? <ThemePage id={id!} />
        : kind === "stock" ? <StockPage id={id!} />
        : kind === "user" ? <UserPage id={id!} />
        : kind === "today" ? <TodayPage id={id!} />
        : <BookList />}
    </main>
  );
}

function BookList() {
  const books = useApi<Book[]>("/api/books");
  if (!books) return <p>Loading…</p>;
  if (books.length === 0) return <p>No books yet.</p>;
  return (
    <ul>
      {books.map((book) => (
        <li key={book.id}><a href={`/books/${book.id}`}>{book.title}</a></li>
      ))}
    </ul>
  );
}

function BookPage({ id }: { id: string }) {
  const book = useApi<Book>(`/api/books/${id}`);
  if (book === undefined) return <p>Loading…</p>;
  return (
    <>
      <title>{book ? `${book.title} | Books` : "Not found"}</title>
      {book && <meta property="og:title" content={book.title} />}
      <p>{book ? `${book.title}, by ${book.author}` : "There is no such book."}</p>
      <a href="/">All books</a>
    </>
  );
}

// Booleans, and a list in a list.
type Shop = { name: string; open: boolean; shelves: { label: string; isNew: boolean; tags: string[] }[] };
function ShopPage({ id }: { id: string }) {
  const shop = useApi<Shop>(`/api/shop/${id}`);
  if (!shop) return <p>Loading…</p>;
  return (
    <section className={shop.open ? "open" : "closed"}>
      <h2 title={shop.name}>{shop.name}</h2>
      {shop.open ? <b>Open now</b> : <i>Closed</i>}
      {shop.shelves.map((s) => (
        <div key={s.label}>
          <h3>{s.label}{s.isNew && <em>new</em>}</h3>
          <ul>{s.tags.map((t) => <li key={t}>{t}</li>)}</ul>
        </div>
      ))}
    </section>
  );
}

// Computes with a value.
function PricePage({ id }: { id: string }) {
  const p = useApi<{ name: string; price: number; stock: number }>(`/api/price/${id}`);
  if (!p) return <p>Loading…</p>;
  return <p>{p.name}: ${p.price.toFixed(2)} {p.stock < 5 && <b>Almost gone</b>}</p>;
}

// Compares a string with one no probe would guess.
function OrderPage({ id }: { id: string }) {
  const o = useApi<{ item: string; status: string }>(`/api/orders/${id}`);
  if (!o) return <p>Loading…</p>;
  return <p>{o.item}: {o.status === "paid" ? "Thank you" : `waiting (${o.status})`}</p>;
}

// Two requests, the URL's own value, null, and a word looked up in a table.
const roles: Record<string, string> = { admin: "Runs the shop", guest: "Just looking" };
function UserPage({ id }: { id: string }) {
  const user = useApi<{ name: string; role: string; bio: string | null }>(`/api/user/${id}`);
  const loans = useApi<Book[]>(`/api/user/${id}/loans`);
  if (!user || !loans) return <p>Loading…</p>;
  return (
    <section>
      <h2>{user.name} (@{id})</h2>
      <p>{roles[user.role] ?? "Member"}</p>
      {user.bio && <blockquote>{user.bio}</blockquote>}
      {loans.length > 0 ? <ol>{loans.map((b) => <li key={b.id}>{b.title}</li>)}</ol> : <p>Nothing borrowed</p>}
    </section>
  );
}

// Shows the time.
function TodayPage({ id }: { id: string }) {
  const b = useApi<Book>(`/api/today/${id}`);
  if (!b) return <p>Loading…</p>;
  return <p>{b.title}, read on {new Date().toISOString().slice(0, 10)}</p>;
}

// A word the code puts together, a Map, a list of words, a switch, and formats.
const paid = ["pa", "id"].join("");
const icons = new Map([["card", "Card"], ["cash", "Cash"]]);
const yen = new Intl.NumberFormat("ja-JP", { style: "currency", currency: "JPY" });
type Order = { status: string; by: string; kind: string; total: number; rate: number; at: string; code: string };
function HardPage({ id }: { id: string }) {
  const o = useApi<Order>(`/api/hard/${id}`);
  if (!o) return <p>Loading…</p>;
  let kind = "Other";
  switch (o.kind) {
    case "gift": kind = "A gift"; break;
    case "loan": kind = "A loan"; break;
  }
  return (
    <dl>
      <dt>{o.code.toUpperCase()}</dt>
      <dd>{o.status === paid ? "Thank you" : "Waiting"}</dd>
      <dd>{icons.get(o.by) ?? "Unknown"}</dd>
      <dd>{["gift", "loan"].includes(o.kind) && <b>Not sold</b>} {kind}</dd>
      <dd>{yen.format(o.total)}, {o.rate.toLocaleString("en-US", { style: "percent", maximumFractionDigits: 1 })}, {o.total.toLocaleString("de-DE", { minimumFractionDigits: 2 })}</dd>
      <dd>{new Date(o.at).toLocaleDateString("ja-JP", { timeZone: "Asia/Tokyo", dateStyle: "full" })}</dd>
      <dd>{new Date(o.at).toLocaleString("en-US", { timeZone: "America/New_York" })}</dd>
    </dl>
  );
}

// Puts its list in order, which a template cannot.
function SortedPage({ id }: { id: string }) {
  const books = useApi<Book[]>(`/api/sorted/${id}`);
  if (!books) return <p>Loading…</p>;
  return <ul>{[...books].sort((a, b) => (a.title < b.title ? -1 : 1)).map((b) => <li key={b.id}>{b.title}</li>)}</ul>;
}

// Depends on the visitor's browser.
function ThemePage({ id }: { id: string }) {
  const b = useApi<Book>(`/api/theme/${id}`);
  if (!b) return <p>Loading…</p>;
  return <p className={localStorage.getItem("theme") ?? "light"}>{b.title}</p>;
}

// A number only compared, never shown.
function StockPage({ id }: { id: string }) {
  const p = useApi<{ name: string; stock: number }>(`/api/stock/${id}`);
  if (!p) return <p>Loading…</p>;
  return <p className={p.stock === 0 ? "none" : "some"}>{p.name} {p.stock === 0 ? <i>Sold out</i> : p.stock < 5 ? <b>Only {p.stock} left</b> : <span>In stock</span>}</p>;
}

function useApi<T>(path: string) {
  const [data, setData] = useState<T | null>();
  useEffect(() => {
    fetch(path).then((r) => (r.ok ? r.json() : null)).then(setData);
  }, [path]);
  return data;
}
