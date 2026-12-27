import { NavLink, Outlet } from 'react-router'
import { useBearStore } from './store.ts'

function App() {
  const bears = useBearStore((state) => state.bears)
  const increasePopulation = useBearStore((state) => state.increasePopulation)

  return (
    <>
      <nav>
        <NavLink to="/" end>
          Home
        </NavLink>{' '}
        <NavLink to="/about">About</NavLink>
      </nav>
      <button type="button" onClick={increasePopulation}>
        {bears} around here
      </button>
      <Outlet />
    </>
  )
}

export default App
