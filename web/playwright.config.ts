import { defineConfig } from '@playwright/test'

// Suppress Playwright's automatic error-context attachment, including form values.
process.env.PLAYWRIGHT_NO_COPY_PROMPT = '1'

export default defineConfig({
  testDir: './tests/e2e',
  outputDir: (process.env.EVIDENCE_DIR ?? '/evidence') + '/runner',
  workers: 1,
  retries: 0,
  preserveOutput: 'never',
  timeout: 120_000,
  expect: { timeout: 7000 },
  reporter: './tests/e2e/reporter.ts',
  use: {
    baseURL: 'https://web',
    ignoreHTTPSErrors: true,
    locale: 'zh-CN',
    actionTimeout: 8000,
    trace: 'off', screenshot: 'off', video: 'off',
    serviceWorkers: 'block',
  },
  projects: ['chromium', 'webkit'].map(name => ({
    name, use: { browserName: name as 'chromium' | 'webkit', viewport: { width: 1440, height: 900 } },
  })),
})

