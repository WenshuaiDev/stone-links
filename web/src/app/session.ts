import { createContext, useContext, useState, useSyncExternalStore } from 'react'
import { QueryCache, QueryClient } from '@tanstack/react-query'
import { ErrorReason } from '@/gen/common/v1/error_pb'
import type { SessionInfo } from '@/gen/identity/v1/auth_pb'
import type { User } from '@/gen/identity/v1/user_pb'
import { ApiFailure, makeClient, routes } from '@/lib/client'

export const queryClient = new QueryClient({
  queryCache: new QueryCache({
    onError(error, query) {
      // Do not retain a previously visible row after losing access to it.
      if (error instanceof ApiFailure && [403, 404, 503].includes(error.issue?.code ?? 0)) {
        query.setState({ data: undefined, dataUpdatedAt: 0 })
      }
    },
  }),
  defaultOptions: {
    queries: { retry: false, refetchOnWindowFocus: false, refetchOnReconnect: false, networkMode: 'always' },
    mutations: { retry: false, gcTime: 0, networkMode: 'always' },
  },
})

export const filtersKey = 'admin.users'
type State = {
  epoch: number
  identity?: SessionInfo
  checking?: boolean
  unavailable?: unknown
  logoutPending?: boolean
  notice?: string
  warning?: unknown
}
let current: State = { epoch: 0, checking: true }
const listeners = new Set<() => void>()
function subscribe(fn: () => void) {
  listeners.add(fn)
  return () => { listeners.delete(fn) }
}
function update(next: State) {
  current = next
  listeners.forEach(fn => fn())
}

let channel: BroadcastChannel | undefined
let verification = 0
let generation = 0
// Background revalidation can cause related queries to re-run. They must
// remain passive until an actual user interaction takes place.
let automatic = false
let pending: ReturnType<typeof setTimeout> | undefined
let refreshingWrite = false
export const listMemory = new Map<string, unknown>()
type ListDraft<T> = { key: string; epoch: number; revision: string; value: T }
const listDrafts = new Map<string, ListDraft<unknown>>()
function clearFilters() {
  listMemory.clear()
  listDrafts.clear()
  try { sessionStorage.removeItem(filtersKey) } catch { /* storage may be restricted */ }
}

// The server's absolute deadline stays fixed for this login. Neither a
// credential nor a derivative of one belongs in browser storage.
function filterOwner(identity?: SessionInfo) {
  const expires = identity?.absoluteExpiresAt
  if (!identity?.user || !identity.permissions.includes('identity.user.read') || !expires) return
  return `${identity.user.id}:${expires.seconds}:${expires.nanos}:${identity.accessRevision}`
}

export function readFilters(identity = current.identity): unknown {
  try {
    const saved = sessionStorage.getItem(filtersKey)
    if (saved === null) return
    const owner = filterOwner(identity)
    const item = JSON.parse(saved)
    if (owner && item?.owner === owner) return item.filters
  } catch { /* Ignore unreadable or malformed filters. */ }
  clearFilters()
}

function storeFilters(owner: string, filters: unknown) {
  try { sessionStorage.setItem(filtersKey, JSON.stringify({ owner, filters })) } catch { /* tab memory only */ }
}

export function saveFilters(epoch: number, filters: unknown) {
  const owner = filterOwner(current.identity)
  if (!owner || epoch !== current.epoch || current.logoutPending) return
  storeFilters(owner, filters)
}

function replaceIdentity(next: Partial<State>, notify = true) {
  generation++
  refreshingWrite = false
  clearTimeout(pending)
  queryClient.clear()
  clearFilters()
  update({ epoch: current.epoch + 1, ...next })
  if (notify) channel?.postMessage('refresh')
}
export const clearNotice = () => update({ ...current, notice: undefined, warning: undefined })
export const notify = (notice: string) => update({ ...current, notice, warning: undefined })
export const signedIn = (identity: SessionInfo) => replaceIdentity({ identity })
export const signedOut = (notice: string) => replaceIdentity({ notice })

export const api = makeClient({
  epoch: () => generation,
  passive: () => automatic,
  async beforeChange(requireCurrent) {
    const epoch = current.epoch
    if (!await recheck({ passive: true, submitting: !requireCurrent })) throw new ApiFailure({})
    if (epoch !== current.epoch) throw new DOMException('已取消', 'AbortError')
  },
  async afterChange() {
    // A segmented operation needs the new snapshot before its next segment.
    // Do not start a competing timer-based refresh in the meantime.
    clearTimeout(pending)
    const epoch = current.epoch
    if (!await recheck({ passive: true }) || epoch !== current.epoch) throw new DOMException('已取消', 'AbortError')
  },
  observe({ revision, forbidden, changed }) {
    if (!current.identity || loggingOut) return
    if (changed) {
      refreshingWrite = true
      channel?.postMessage('access')
    }
    const stale = !!revision && revision !== current.identity.accessRevision
    if (changed || forbidden || stale) {
      clearTimeout(pending)
      pending = setTimeout(() => {
        if (!loggingOut && current.identity) {
          if (stale && !refreshingWrite) void verifyForeground()
          else void recheck({ passive: true })
        }
      }, 0)
    }
    return !stale
  },
  csrf: () => current.identity?.csrfToken,
  expired() {
    if (current.identity) {
      replaceIdentity({ notice: current.logoutPending ? '已确认当前会话失效' : '登录已失效，请重新登录', warning: current.warning })
    } else {
      clearFilters()
      update({ ...current, checking: false, unavailable: undefined })
    }
  },
})

export const useIdentity = () => useSyncExternalStore(subscribe, () => current)
export const PrivateSession = createContext<{ epoch: number; user: User; permissions: readonly string[]; revision: string } | null>(null)
export function usePrivateSession() {
  const session = useContext(PrivateSession)
  if (!session) throw new Error('受保护页面必须在已认证的路由中渲染')
  return session
}
export const useUser = () => usePrivateSession().user

// Only navigation within this tab and authorization revision may restore
// unfinished filters or selections. Never persist them with submitted filters.
export function useListDraft<T>(key: string, initial: T) {
  const { epoch, revision } = usePrivateSession()
  const [entry, setEntry] = useState(() => listDrafts.get(key) as ListDraft<T> | undefined)
  const value = entry?.key === key && entry.epoch === epoch && entry.revision === revision ? entry.value : initial
  function change(next: T) {
    if (current.epoch !== epoch || current.identity?.accessRevision !== revision || current.logoutPending) return
    const draft = { key, epoch, revision, value: next }
    listDrafts.set(key, draft)
    setEntry(draft)
  }
  return [value, change] as const
}

export const useCan = (operation: string) => usePrivateSession().permissions.includes(operation)
export function useIdentityKey() {
  const { epoch, user, revision } = usePrivateSession()
  return [location.origin, user.id, epoch, revision] as const
}
type FilterSnapshot = { owner: string; filters: unknown }
export async function recheck(options: { protect?: boolean; warning?: unknown; restore?: FilterSnapshot; passive?: boolean; submitting?: boolean } = {}): Promise<boolean> {
  const request = ++verification
  const epoch = current.epoch
  if (options.protect || options.warning) {
    update({ ...current, checking: !!options.protect, unavailable: undefined, warning: options.warning ?? current.warning })
  }
  try {
    const { session } = await api(routes.getMe, {}, undefined, !!options.passive)
    if (!session) return false
    if (request !== verification || epoch !== current.epoch) return false
    if (!current.identity && options.warning) {
      replaceIdentity({ identity: session, warning: options.warning })
    } else if (current.identity && (current.identity.csrfToken !== session!.csrfToken
        || current.identity.user?.id !== session?.user?.id)) {
      replaceIdentity({ identity: session }, false)
    } else {
      // A restored tab may have missed every broadcast, and a user landing
      // on a 403 will never mount the list that normally reads these filters.
      if (!current.identity) {
        const saved = options.restore
        if (saved && saved.owner === filterOwner(session)) storeFilters(saved.owner, saved.filters)
        else readFilters(session)
      }
      const prev = current.identity
      const changed = prev && (prev.accessRevision !== session.accessRevision ||
        prev.permissions.length !== session.permissions.length || prev.permissions.some(p => !session.permissions.includes(p)))
      let remount = false
      if (changed) {
        if (options.passive) automatic = true
        generation++
        queryClient.clear()
        listDrafts.clear()
        // Global revisions also change when a different user finishes setup.
        // Re-fetch the current query set without unmounting a pending form,
        // or a credential just issued by this tab. The API checks the target
        // and its version again at commit. Losing a capability always closes it.
        const revoked = prev.permissions.some(p => !session.permissions.includes(p))
        remount = (!refreshingWrite && !options.submitting) || revoked
        // Submitted search criteria can be re-applied to the new, independently
        // authorized query. Never carry result rows or selections across revisions.
        const saved = !revoked && readFilters(prev)
        if (remount) clearFilters()
        const owner = filterOwner(session)
        if (owner && saved) storeFilters(owner, saved)
      }
      refreshingWrite = false
      update({ ...current, epoch: epoch + Number(remount), identity: session, checking: false, unavailable: undefined })
    }
    return true
  } catch (error) {
    if (request !== verification || epoch !== current.epoch) return false
    if (error instanceof ApiFailure && error.reason === ErrorReason.SESSION_INVALID) return false
    if (!current.identity || current.checking || current.logoutPending || options.passive) {
      update({ ...current, checking: false, unavailable: error })
    } else update({ ...current, warning: error, unavailable: error })
    return false
  }
}

let loggingOut = false
export async function logout() {
  if (loggingOut || !current.identity?.permissions.includes('identity.self.logout')) return
  loggingOut = true
  const epoch = current.epoch
  update({ ...current, logoutPending: true, checking: true, unavailable: undefined })
  try {
    await api(routes.logout, {})
    signedOut('已安全退出')
  } catch (error) {
    if (epoch === current.epoch) await recheck({ protect: true, warning: error })
  } finally {
    loggingOut = false
  }
}

let masking = 0
async function verifyForeground() {
  if (loggingOut || current.checking || !current.identity) return
  const ticket = ++masking
  automatic = true
  document.documentElement.dataset.verifying = ''
  try { await recheck({ passive: true }) }
  finally {
    if (ticket === masking) requestAnimationFrame(() => {
      if (ticket === masking) delete document.documentElement.dataset.verifying
    })
  }
}

export function startIdentity() {
  let timer: ReturnType<typeof setTimeout> | undefined
  let previous: SessionInfo | undefined
  subscribe(() => {
    if (current.identity === previous) return
    previous = current.identity
    clearTimeout(timer)
    if (!previous) return
    const next = previous.nextChangeAt
    const bound = next ? Number(next.seconds) * 1000 + next.nanos / 1e6 - Date.now() : Infinity
    timer = setTimeout(() => {
      if (!document.hidden && !loggingOut && !current.checking) void verifyForeground()
    }, Math.max(1000, Math.min(29_000, bound)))
  })
  const foreground = () => { if (!document.hidden) void verifyForeground() }
  const active = (event: Event) => { if (event.isTrusted) automatic = false }
  for (const name of ['pointerdown', 'keydown', 'input']) document.addEventListener(name, active, true)
  channel = typeof BroadcastChannel === 'function' ? new BroadcastChannel('admin.identity') : undefined
  if (channel) channel.onmessage = event => {
    automatic = true
    if (event.data === 'access') { foreground(); return }
    replaceIdentity({ checking: true }, false)
    void recheck({ passive: true })
  }
  window.addEventListener('focus', foreground)
  window.addEventListener('popstate', foreground)
  document.addEventListener('visibilitychange', foreground)
  window.addEventListener('pagehide', () => {
    document.documentElement.style.visibility = 'hidden'
  })
  window.addEventListener('pageshow', event => {
    if (!event.persisted) return
    automatic = true
    // Keep only this tab's submitted filters in this single verification.
    // A failed, superseded or different login must not restore them on retry.
    const owner = !current.logoutPending && filterOwner(current.identity)
    const filters = owner ? readFilters() : undefined
    const restore = owner && filters !== undefined ? { owner, filters } : undefined
    replaceIdentity({ checking: true }, false)
    requestAnimationFrame(() => { document.documentElement.style.visibility = '' })
    void recheck({ restore, passive: true })
  })
  void recheck({ passive: true })
}

