import { useQuery } from '@tanstack/react-query'
import { z } from 'zod'
import { api, readFilters, useIdentityKey, useUser } from '@/app/session'
import { UserStatus, type User } from '@/gen/identity/v1/user_pb'
import { routes, idPattern } from '@/lib/client'
import { keywordSchema } from '@/lib/validation'

const filterSchema = z.object({
  page: z.number().int().min(1).max(1_000_000),
  pageSize: z.union([z.literal(10), z.literal(20), z.literal(50), z.literal(100)]),
  keyword: keywordSchema,
  role: z.union([z.enum(['admin', 'member', '']), z.string().regex(idPattern)]),
  status: z.enum(['enabled', 'disabled', '']),
})

export type Filters = z.infer<typeof filterSchema>
export const initial: Filters = { page: 1, pageSize: 20, keyword: '', role: '', status: '' }

export function loadFilters() {
  return filterSchema.safeParse(readFilters()).data ?? initial
}

function params({ keyword, page, pageSize, status, role }: Filters) {
  return {
    page, pageSize, keyword: keyword || undefined,
    status: status ? (status === 'enabled' ? UserStatus.ENABLED : UserStatus.DISABLED) : undefined,
    roleId: idPattern.test(role) ? role : undefined,
    platformAdmin: role === 'admin' ? true : role === 'member' ? false : undefined,
  }
}

export function matches(user: User, filters: Filters) {
  const { keyword, roleId, platformAdmin, status } = params(filters)
  const asciiFold = (s: string) => s.replace(/[A-Z]/g, ch => ch.toLowerCase())
  return (!keyword || [user.displayName, user.username].some(field => asciiFold(field).includes(asciiFold(keyword))))
    && (platformAdmin === undefined || platformAdmin === user.platformAdmin) && (!roleId || user.roles.some(r => r.id === roleId)) && (!status || status === user.status)
}

export function useUsers(filters: Filters) {
  const admin = useUser().platformAdmin
  const key = useIdentityKey()
  return useQuery({
    queryKey: ['users', ...key, filters],
    queryFn: ({ signal }) => api(routes.listUsers, params(admin ? filters : { ...filters, role: '' }), signal),
  })
}

export function useDetails(id: string) {
  const key = useIdentityKey()
  return useQuery({
    queryKey: ['users', ...key, id],
    queryFn: async ({ signal }) => (await api(routes.getUser, { id }, signal)).user!,
  })
}

export async function probe(username: string, signal: AbortSignal, id?: string) {
  if (id) return (await api(routes.getUser, { id }, signal)).user
  // A substring hit is insufficient to attribute a create operation.
  for (let page = 1; page <= 1_000_000; page++) {
    const { users, total } = await api(routes.listUsers, { keyword: username, page, pageSize: 100 }, signal)
    const match = users.find(user => user.username === username)
    if (match) return match
    if (BigInt(page) * 100n >= total) break
  }
}

