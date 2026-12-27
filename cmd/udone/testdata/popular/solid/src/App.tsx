import { createSignal, Loading } from 'solid-js'
import { paths, Router } from './router.ts'

function App() {
  const [count, setCount] = createSignal(0)

  return (
    <Router>
      {(props) => (
        <>
          <nav>
            <a href={paths()}>Home</a> <a href={paths.about()}>About</a>
          </nav>
          <button type="button" onClick={() => setCount((count) => count + 1)}>
            Count is {count()}
          </button>
          <Loading fallback={<main>Loading…</main>}>{props.children}</Loading>
        </>
      )}
    </Router>
  )
}

export default App
