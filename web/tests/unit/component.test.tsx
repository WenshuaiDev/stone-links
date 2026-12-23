// @vitest-environment jsdom
import '@testing-library/jest-dom/vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it } from 'vitest'
import { Field } from '@/components/Field'

it('W04 W12 · 密码标签、显隐、可访问错误和键盘焦点', async () => {
  const keyboard = userEvent.setup()
  render(<Field label="新密码" type="password" error="请先输入" />)
  const input = screen.getByLabelText('新密码')
  await keyboard.tab()
  expect(input).toHaveFocus()
  expect(input).toHaveAccessibleDescription('请先输入')
  expect(input).toHaveAttribute('type', 'password')
  await keyboard.tab()
  await keyboard.keyboard('{Enter}')
  expect(input).toHaveAttribute('type', 'text')
  expect(screen.getByRole('button')).toHaveAccessibleName('隐藏新密码')
})

