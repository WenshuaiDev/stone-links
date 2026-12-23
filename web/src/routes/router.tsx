import { createRootRoute, createRoute, createRouter } from '@tanstack/react-router'
import { Account, ErrorPage, Shell, Workbench } from '@/app/Shell'
import { extensions } from '@/app/extensions'
import { PublicForm } from '@/features/auth/Forms'
import { Users, UserDetail } from '@/features/users/Pages'
import { Roles, RoleDetail, NewRole } from '@/features/access/Roles'
import { Grants, GrantDetail } from '@/features/access/Grants'
import { Wizard, type Prefill } from '@/features/access/Wizard'
import { AuditDetail, Audits, type AuditFilter } from '@/features/access/Audits'
import { Inspector, Mine } from '@/features/access/Inspection'
import { idPattern } from '@/lib/client'

const root = createRootRoute({
  component: Shell,
  notFoundComponent: () => <ErrorPage title="404 · 未找到页面" />,
  errorComponent: () => <ErrorPage title="页面暂时无法加载" />,
})

function ids(input: Record<string, unknown>, allowed: string[]) {
  return Object.fromEntries(Object.entries(input).filter(([k, v]) =>
    allowed.includes(k) && typeof v === 'string' && idPattern.test(v)))
}

const parent = { getParentRoute: () => root }
const user = createRoute({
  ...parent, path: '/system/users/$id',
  component: () => <UserDetail key={user.useParams().id} id={user.useParams().id} />,
})
const role = createRoute({
  ...parent, path: '/system/roles/$id',
  component: () => <RoleDetail key={role.useParams().id} id={role.useParams().id} />,
})
const grant = createRoute({
  ...parent, path: '/system/grants/$id',
  component: () => <GrantDetail key={grant.useParams().id} id={grant.useParams().id} />,
})
const add = createRoute({
  ...parent, path: '/system/grants/new',
  validateSearch: (s): Prefill => ids(s, ['roleId', 'subjectId', 'copyId']),
  component: () => <Wizard prefill={add.useSearch()} />,
})
const edit = createRoute({
  ...parent, path: '/system/grants/$id/edit',
  component: () => <Wizard id={edit.useParams().id} />,
})
const audits = createRoute({
  ...parent, path: '/system/audits',
  validateSearch: (s): AuditFilter => ids(s, ['clientRequestId', 'batchId']),
  component: () => <Audits key={JSON.stringify(audits.useSearch())} filter={audits.useSearch()} />,
})
const audit = createRoute({
  ...parent, path: '/system/audits/$id',
  validateSearch: (s): AuditFilter => ids(s, ['clientRequestId', 'batchId']),
  component: () => <AuditDetail key={audit.useParams().id} id={audit.useParams().id} filter={audit.useSearch()} />,
})
function ModulePage({ module, section }: { module: string; section?: string }) {
  const Page = extensions().find(m => m.namespace === module)?.Page
  // Sheets belong to a single section, including when changing sections via browser history.
  return Page ? <Page key={module + '/' + (section ?? '')} section={section} /> : <ErrorPage title="404 · 未找到页面" />
}

const extension = createRoute({
  ...parent, path: '/extensions/$module',
  component: () => <ModulePage {...extension.useParams()} />,
})
const section = createRoute({
  ...parent, path: '/extensions/$module/$section',
  component: () => <ModulePage {...section.useParams()} />,
})

const routeTree = root.addChildren([
  createRoute({ ...parent, path: '/', component: Workbench }),
  createRoute({ ...parent, path: '/login', component: () => <PublicForm setup={false} /> }),
  createRoute({ ...parent, path: '/set-password', component: () => <PublicForm setup /> }),
  createRoute({ ...parent, path: '/account', component: Account }),
  createRoute({ ...parent, path: '/account/permissions', component: Mine }),
  createRoute({ ...parent, path: '/system/users', component: Users }),
  createRoute({ ...parent, path: '/system/roles', component: Roles }),
  createRoute({ ...parent, path: '/system/roles/new', component: NewRole }),
  createRoute({ ...parent, path: '/system/grants', component: () => <Grants /> }),
  createRoute({ ...parent, path: '/system/grants/inspect', component: Inspector }),
  user, role, grant, add, edit, audits, audit, extension, section,
])

export const router = createRouter({ routeTree, defaultPreload: false })

declare module '@tanstack/react-router' {
  interface Register { router: typeof router }
}
