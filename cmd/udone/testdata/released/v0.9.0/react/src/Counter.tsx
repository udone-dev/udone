import { useState } from "react";

type Props = { title: string; items: string[] };

export default function Counter(props: Props) {
  const [count, setCount] = useState(0);
  return (
    <section className="counter">
      <h1>{props.title}</h1>
      <button type="button" onClick={() => setCount((c) => c + 1)}>
        count: {count}
      </button>
      <ul>
        {props.items.map((item) => (
          <li key={item}>{item}</li>
        ))}
      </ul>
    </section>
  );
}
