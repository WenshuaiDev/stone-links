import { defineConfig } from '@playwright/test'
import base from '../../playwright.config'

export default defineConfig({
  ...base,
  testDir: '.',
  testMatch: 'extensions.spec.ts',
  reporter: '../e2e/reporter.ts',
})
