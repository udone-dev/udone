import { createFileRoute } from '@tanstack/react-router'
import * as React from 'react'
import { queryOptions, useSuspenseQuery } from '@tanstack/react-query'

const aboutQueryOptions = queryOptions({
  queryKey: ['about'],
  queryFn: async () => ({ title: 'About' }),
})

export const Route = createFileRoute('/about')({
  loader: ({ context: { queryClient } }) =>
    queryClient.ensureQueryData(aboutQueryOptions),
  component: AboutComponent,
})

function AboutComponent() {
  const about = useSuspenseQuery(aboutQueryOptions).data

  return (
    <div className="p-2">
      <h3>{about.title}</h3>
    </div>
  )
}
