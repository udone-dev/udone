import { useLoaderData } from 'react-router'
import type { loader } from './about-loader.ts'

export default function About() {
  const { title } = useLoaderData<typeof loader>()

  return <h1>{title}</h1>
}
