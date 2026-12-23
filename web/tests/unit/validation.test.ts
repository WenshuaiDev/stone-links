import { expect, it } from 'vitest'
import { create } from '@bufbuild/protobuf'
import { timestampFromDate } from '@bufbuild/protobuf/wkt'
import { UserSchema, UserStatus } from '@/gen/identity/v1/user_pb'
import { changePasswordSchema, keywordSchema, loginSchema, setPasswordSchema, userSchema } from '@/lib/validation'
import { landingPath, permitted } from '@/lib/navigation'
import { dateTime } from '@/lib/utils'
import { actions } from '@/features/users/actions'

const form = { username: 'Ada', displayName: '李 白', email: '', phone: '' }
const profile = (values: Partial<typeof form>) => userSchema.safeParse({ ...form, ...values }).success

it('U01 U02 · 按码点规范化用户名和姓名，拒绝控制符与非 ASCII 用户名', () => {
  expect(userSchema.parse({ ...form, username: ' Us.E-R_2 ', displayName: ' 李 白 ' })).toMatchObject({ username: 'us.e-r_2', displayName: '李 白' })
  for (const username of ['ab', 'a'.repeat(33), '2ab', '中文名字', '    ', 'aa b', 'Key', 'aaa\n']) expect(profile({ username })).toBe(false)
  for (const username of ['abc', 'a'.repeat(32), 'a._-0']) expect(profile({ username })).toBe(true)
  for (const displayName of ['', ' ', '\u200b', 'a\u0000', 'a\r', '🌊'.repeat(65)]) expect(profile({ displayName })).toBe(false)
  for (const displayName of ['点', '🌊'.repeat(64)]) expect(profile({ displayName })).toBe(true)
})

it('U02 · 姓名必须包含可见的字母、数字、标点或符号，允许附加组合符', () => {
  const invisible = ['\u034f', '\ufe0f', '\u115f', '\u1160', '\u3164', '\uffa0', '\u2800']
  for (const displayName of [...invisible, invisible.join(' '), '\u0301']) expect(profile({ displayName })).toBe(false)
  for (const displayName of ['李', '2', '。', '★', 'e\u0301', '李\u034f', '☀\ufe0f', invisible.join('') + '白']) {
    expect(userSchema.parse({ ...form, displayName }).displayName).toBe(displayName)
  }
})

it('U06 · 邮箱、手机号边界和大小写', () => {
  const longest = 'a'.repeat(64) + '@' + ['b'.repeat(63), 'c'.repeat(63), 'd'.repeat(61)].join('.')
  for (const email of ['', longest, 'HI+one@EXAMPLE.org', 'a.b@example-site.test']) expect(profile({ email })).toBe(true)
  for (const email of [longest + 'f', 'a'.repeat(65) + '@test.cn', 'a..b@abc.cn', 'a@a-.cn', 'a@b', '.x@a.cn', 'x.@a.cn', 'a@b@c.com', '中文@a.com']) expect(profile({ email })).toBe(false)
  for (const phone of ['', '0000000', '+' + '0'.repeat(15)]) expect(profile({ phone })).toBe(true)
  for (const phone of ['++1234567', '0'.repeat(6), '0'.repeat(16), '123-4567', ' 123 4567 ']) expect(profile({ phone })).toBe(false)
  expect(userSchema.parse({ ...form, email: 'A@DOMAIN.TEst', phone: ' +0000000 ' })).toMatchObject({ email: 'A@domain.test', phone: '+0000000' })
})

it('A03 W04 · NFC、空白、长度和确认值', () => {
  const token = 'a'.repeat(43)
  const valid = (value: string, confirm = value) => setPasswordSchema.safeParse({ token, newPassword: value, confirm }).success
  expect(valid('e\u0301'.repeat(15), 'é'.repeat(15))).toBe(true)
  expect(valid('星'.repeat(128))).toBe(true)
  expect(valid(' ' + '星'.repeat(13) + ' ')).toBe(true)
  for (const value of ['a'.repeat(14), '🌅'.repeat(129), ' '.repeat(15), '\r' + 'a'.repeat(15)]) expect(valid(value)).toBe(false)
  expect(valid('a'.repeat(16), 'b'.repeat(16))).toBe(false)
  const same = 'x'.repeat(20)
  expect(changePasswordSchema.safeParse({ currentPassword: same, newPassword: same, confirm: same }).success).toBe(false)
  expect(loginSchema.safeParse({ username: 'ADMIN', password: 'x' }).success).toBe(true)
  expect(loginSchema.safeParse({ username: 'ADMIN', password: '' }).success).toBe(false)
})

it('Q03 C07 · 字面搜索和上海时区', () => {
  expect(keywordSchema.parse(' %+_\\ ')).toBe('%+_\\')
  expect(keywordSchema.safeParse('🙂'.repeat(64)).success).toBe(true)
  expect(keywordSchema.safeParse('🙂'.repeat(65)).success).toBe(false)
  expect(dateTime(timestampFromDate(new Date('2026-12-31T16:24:38.493Z')))).toBe('2027-01-01 00:24:38')
  expect(dateTime()).toBe('从未登录')
})

it('W01 · 返回地址限明确定义且有权的路由', () => {
  const member = ['identity.self.read', 'identity.self.permissions']
  const operator = [...member, 'identity.user.read']
  for (const input of ['//other.local', 'https://other.local', '/%2Fevil', '/%252Fevil', '/\\bad', '/system/users?x=y', '/account#fragment', ' /account', '/system/users/../account', '/login', null]) {
    expect(landingPath(input, operator)).toBe('/')
  }
  expect(landingPath('/system/users', member)).toBe('/')
  expect(landingPath('/account', member)).toBe('/account')
  expect(landingPath('/system/users', operator)).toBe('/system/users')
  expect(landingPath('/system/users', [])).toBeUndefined()
  expect(landingPath('/', ['identity.grant.create'])).toBe('/system/grants/new')
  expect(landingPath('/', ['identity.audit.security.read'])).toBe('/system/audits')
  expect(permitted('/system/grants/inspect', ['identity.grant.inspect'])).toBe(true)
  expect(permitted('/system/grants/inspect', ['identity.grant.simulate'])).toBe(true)
  const edit = '/system/grants/' + crypto.randomUUID() + '/edit'
  expect(permitted(edit, ['identity.grant.update'])).toBe(false)
  expect(permitted(edit, ['identity.grant.read', 'identity.grant.update'])).toBe(true)
  expect(landingPath('/system/roles', operator)).toBe('/')
  expect(landingPath('/account/permissions', member)).toBe('/account/permissions')
  expect(landingPath('/system/grants/new', [...operator, 'identity.grant.create'])).toBe('/system/grants/new')
})

it('U12 W06 · 只显示后端对目标允许的操作，与角色标签无关', () => {
  const own = actions(create(UserSchema, { status: UserStatus.ENABLED, passwordSet: true, allowedActions: ['identity.user.revoke_sessions'] }), true)
  expect(own.disable.visible).toBe(false)
  expect(own.reset.visible).toBe(false)
  expect(own.revoke.visible).toBe(true)
  const pending = actions(create(UserSchema, { status: UserStatus.ENABLED, allowedActions: ['identity.user.reset_password'] }), false)
  expect(pending.revoke.visible).toBe(false)
  expect(pending.reset.name).toBe('重发设密凭证')
  expect(pending.reset.visible).toBe(true)
  const renamed = actions(create(UserSchema, { roles: [{ name: '权限管理' }] }), false)
  expect(Object.values(renamed).some(option => option.visible)).toBe(false)
})
