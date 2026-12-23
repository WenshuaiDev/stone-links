import { extensions } from '@/app/extensions'
import { idPattern } from './client'

// Use the same allow-list for navigation, bookmarks and post-login returns.
export function requirement(path: string): string[] | undefined {
  if (path === '/' || path === '/account') return ['identity.self.read']
  if (path === '/account/permissions') return ['identity.self.permissions']
  if (path === '/system/grants/inspect') return ['identity.grant.simulate', 'identity.grant.inspect']
  if (path === '/system/roles/new') return ['identity.role.create']
  if (path === '/system/grants/new') return ['identity.grant.create']
  const [, section, module, id, action, ...rest] = path.split('/')
  if (!path.startsWith('/') || rest.length) return
  if (section === 'extensions' && module && action === undefined) {
    const entry = extensions().find(e => e.namespace === module)
    const destination = id === undefined ? entry : entry?.sections?.find(s => s.id === id)
    return destination && [...destination.anyPermissions]
  }
  if (section !== 'system' || (id !== undefined && !idPattern.test(id))) return
  if (module === 'grants' && action === 'edit') return ['identity.grant.read', 'identity.grant.update']
  if (action !== undefined) return
  switch (module) {
    case 'users': return ['identity.user.read']
    case 'roles': return ['identity.role.read']
    case 'grants': return ['identity.grant.read']
    case 'audits': return ['identity.audit.authorization.read', 'identity.audit.security.read']
  }
}

export const protectedPath = (path: string) => !!requirement(path)
export function permitted(path: string, permissions: readonly string[]) {
  const required = requirement(path)
  if (!required) return false
  const has = (code: string) => permissions.includes(code)
  return path.startsWith('/system/grants/') && path.endsWith('/edit') ? required.every(has) : required.some(has)
}

export function landingPath(returnTo: string | null, permissions: readonly string[]) {
  if (returnTo && permitted(returnTo, permissions)) return returnTo
  return ['/', '/system/users', '/system/roles', '/system/roles/new', '/system/grants', '/system/grants/new',
    '/system/grants/inspect', '/system/audits', '/account/permissions', ...extensions().map(e => '/extensions/' + e.namespace)]
    .find(path => permitted(path, permissions))
}
