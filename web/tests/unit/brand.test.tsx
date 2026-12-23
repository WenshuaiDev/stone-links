// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render } from '@testing-library/react'

afterEach(() => {
  cleanup()
  vi.unstubAllEnvs()
  vi.resetModules()
  document.documentElement.removeAttribute('style')
})

it('N08 · 无品牌配置使用本地中性名称和内置插图', async () => {
  const { Brand, Illustration, configureBrand } = await import('@/components/Brand')
  configureBrand()
  const { container } = render(<><Brand /><Illustration /></>)
  expect(document.title).toBe('管理后台')
  expect(container.textContent).toBe('管理后台')
  expect(container.querySelectorAll('img')).toHaveLength(1)
  expect(container.querySelector('img')?.getAttribute('src')).toBe('/mark.svg')
  expect(container.querySelector('svg use')?.getAttribute('href')).toBe('/welcome.svg#good-info')
})

it('登录页使用同源站点背景，缺图时恢复默认背景', async () => {
  vi.stubEnv('VITE_SITE_BACKGROUND', '/local/picture.webp')
  const { LoginBackground } = await import('@/components/Brand')
  const { container } = render(<LoginBackground />)
  const image = container.querySelector('img')!
  expect(image.getAttribute('src')).toBe('/local/picture.webp')
  fireEvent.error(image)
  expect(container.querySelector('img')).toBeNull()
})

it('N08 · 站点替换标志和主题，缺图时回退到内置资源', async () => {
  vi.stubEnv('VITE_SITE_NAME', '站点一')
  vi.stubEnv('VITE_SITE_TITLE', '站点一 · 管理')
  vi.stubEnv('VITE_SITE_ICON', '/local/icon.svg')
  vi.stubEnv('VITE_SITE_BACKGROUND', '/local/picture.webp')
  vi.stubEnv('VITE_SITE_PRIMARY', '#193979')
  const { Brand, Illustration, configureBrand } = await import('@/components/Brand')
  configureBrand()
  const { container } = render(<><Brand /><Illustration /></>)
  expect(document.title).toBe('站点一 · 管理')
  expect(container.textContent).toBe('站点一')
  expect(document.documentElement.style.getPropertyValue('--tblr-primary')).toBe('#193979')
  expect(document.documentElement.style.getPropertyValue('--tblr-primary-rgb')).toBe('25, 57, 121')
  const images = container.querySelectorAll('img')
  expect(Array.from(images, i => i.getAttribute('src'))).toEqual(['/local/icon.svg', '/local/picture.webp'])
  images.forEach(image => fireEvent.error(image))
  expect(container.querySelector('img')?.getAttribute('src')).toBe('/mark.svg')
  expect(container.querySelector('svg')).toBeTruthy()
})

it('N08 · 不可信远程地址和越界路径不会加载', async () => {
  vi.stubEnv('VITE_SITE_ICON', '//outside.example.test/icon.svg')
  vi.stubEnv('VITE_SITE_BACKGROUND', '/a/../b')
  vi.stubEnv('VITE_SITE_PRIMARY', 'url(https://outside.example.test)')
  const { Brand, Illustration, configureBrand } = await import('@/components/Brand')
  configureBrand()
  const { container } = render(<><Brand /><Illustration /></>)
  expect(document.documentElement.style.getPropertyValue('--tblr-primary')).toBe('')
  expect(container.querySelectorAll('img')).toHaveLength(1)
  expect(container.querySelector('img')?.getAttribute('src')).toBe('/mark.svg')
})
