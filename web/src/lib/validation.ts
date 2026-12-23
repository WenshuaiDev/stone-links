import { z } from 'zod'

const length = (v: string) => [...v].length
const plainText = z.string().refine(v => !/[\p{Cc}\p{Cs}\p{Zl}\p{Zp}]/u.test(v), '请移除换行或控制字符')
const trimmed = plainText.transform(value => value.trim())
const password = plainText.transform(v => v.normalize('NFC'))
const currentPassword = password.refine(v => length(v) > 0 && length(v) <= 128, '请输入密码，最多 128 个字符')
const username = trimmed
  .refine(v => /^[a-zA-Z][a-zA-Z0-9._-]{2,31}$/.test(v), '以字母开头，限 3–32 位字母、数字、点、短横线或下划线')
  .transform(v => v.toLowerCase())

const newPassword = password.refine(
  v => !!v.trim() && length(v) >= 15 && length(v) <= 128,
  '请输入 15–128 个字符，不能全部为空格',
)
const confirmation = { newPassword, confirm: password }
const matches = (v: { newPassword: string; confirm: string }) => v.newPassword === v.confirm
const mismatch = { message: '两次输入的密码不一致', path: ['confirm'] }

export const loginSchema = z.object({ username, password: currentPassword })
export const setPasswordSchema = z.object({
  token: plainText.refine(v => /^[\w-]{43}$/.test(v), '请输入完整的 43 位设密凭证'),
  ...confirmation,
}).refine(matches, mismatch)
export const changePasswordSchema = z.object({ currentPassword, ...confirmation })
  .refine(matches, mismatch)
  .refine(v => v.newPassword !== v.currentPassword, { message: '新密码与当前密码相同', path: ['newPassword'] })

function validEmail(value: string) {
  if (value === '') return true
  const [local, domain, extra] = value.split('@')
  if (!local || !domain || extra !== undefined || value.length > 254) return false
  if (!/^[A-Za-z0-9._%+-]{1,64}$/.test(local) || local.startsWith('.') || local.endsWith('.') || local.includes('..')) return false
  return domain.includes('.') && domain.split('.').every(part => /^[A-Za-z0-9-]{1,63}$/.test(part) && !part.startsWith('-') && !part.endsWith('-'))
}

export const keywordSchema = trimmed.refine(v => length(v) <= 64, '关键词不能超过 64 个字符')

// Hangul fillers and the blank Braille pattern are letters or symbols without a visible glyph.
const visibleCharacter = /(?![\u115f\u1160\u3164\uffa0\u2800])[\p{L}\p{N}\p{P}\p{S}]/u

export const userSchema = z.object({
  username,
  displayName: trimmed.refine(v => length(v) <= 64 && visibleCharacter.test(v), '请输入 1–64 个字符，至少包含一个可见字符'),
  role: z.enum(['member', 'admin']),
  email: trimmed.refine(validEmail, '请输入有效的邮箱地址，最长 254 个字符').transform(v => v.replace(/@.*/, part => part.toLowerCase())),
  phone: trimmed.refine(v => !v || /^\+?\d{7,15}$/.test(v), '请输入 7–15 位数字，可在开头加 +'),
})
export type UserForm = z.infer<typeof userSchema>

