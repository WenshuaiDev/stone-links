import { extensions } from '@/app/extensions'
import { idPattern } from './client'

// Use the same allow-list for navigation, bookmarks and post-login returns.
export function requirement(path: string): string[] | undefined {
  if (path === '/' || path === '/account') return ['identity.self.read']
  if (path === '/account/permissions') return ['identity.self.permissions']
  if (path === '/system/grants/inspect') return ['identity.grant.simulate']
  if (path === '/system/grants/new') return ['identity.grant.create']
  const [, section, module, id, action, ...rest] = path.split('/')
  if (!path.startsWith('/') || rest.length || (id !== undefined && !idPattern.test(id))) return
  if (section === 'extensions' && id === undefined && module) {
    const entry = extensions().find(e => e.namespace === module)
    if (entry) return [entry.permission]
  }
  if (section !== 'system') return
  if (module === 'grants' && action === 'edit') return ['identity.grant.update']
  if (action !== undefined) return
  switch (module) {
    case 'users': return ['identity.user.read']
    case 'roles': return ['identity.role.read']
    case 'grants': return ['identity.grant.read']
    case 'audits': return ['identity.audit.authorization.read', 'identity.audit.security.read']
  }
}

export const protectedPath = (path: string) => !!requirement(path)
export const permitted = (path: string, permissions: readonly string[]) =>
  requirement(path)?.some(op => permissions.includes(op)) ?? false

export function landingPath(returnTo: string | null, permissions: readonly string[]) {
  return returnTo && permitted(returnTo, permissions) ? returnTo : '/'
}
