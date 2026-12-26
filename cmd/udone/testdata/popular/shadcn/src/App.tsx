import { useState } from "react"
import { PlusIcon } from "lucide-react"
import { Link, Route, Routes } from "react-router"

import { Button } from "@/components/ui/button"
import { useTheme } from "@/components/theme-provider"
import { Chart } from "@/components/chart"

export function App() {
  const [count, setCount] = useState(0)
  const { theme } = useTheme()

  return (
    <div className="flex min-h-svh p-6">
      <div className="flex max-w-md min-w-0 flex-col gap-4 text-sm leading-loose">
        <nav className="flex gap-2">
          <Link to="/">Home</Link>
          <Link to="/chart">Chart</Link>
        </nav>
        <Button onClick={() => setCount(count + 1)}>
          <PlusIcon /> Count is {count}
        </Button>
        <Routes>
          <Route
            path="/"
            element={<h1 className="font-medium">Project ready!</h1>}
          />
          <Route path="/chart" element={<Chart />} />
        </Routes>
        <div className="font-mono text-xs text-muted-foreground">
          (Press <kbd>d</kbd> to toggle dark mode, now {theme})
        </div>
      </div>
    </div>
  )
}

export default App
