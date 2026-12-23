import { defineConfig } from '@playwright/test'
import base from '../../playwright.config'

export default defineConfig({
  ...base,
  testDir: '.',
  testMatch: ['installed', 'removed', 'reinstalled'].includes(process.env.EXTENSION_PHASE ?? '')
    ? 'coexist.spec.ts' : 'extensions.spec.ts',
  reporter: '../e2e/reporter.ts',
})
