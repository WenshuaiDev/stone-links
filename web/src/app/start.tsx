import '@/tabler.css'
import { createRoot } from 'react-dom/client'
import { RouterProvider } from '@tanstack/react-router'
import { QueryClientProvider } from '@tanstack/react-query'
import { queryClient, startIdentity } from './session'
import { router } from '@/routes/router'
import { configureBrand } from '@/components/Brand'
import { register, type Extension } from './extensions'
import '@/styles.css'

export function start(modules: readonly Extension[]) {
  register(modules)
  configureBrand()
  startIdentity()
  createRoot(document.getElementById('root')!).render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
}
