import type { Reporter, TestCase, TestResult, TestStep, FullResult } from '@playwright/test/reporter'
import { record } from '../isolated'

// Playwright's default failure reporter can include form values, source excerpts
// and accessibility snapshots. Limit durable evidence to an explicit allowlist.
export default class SafeReporter implements Reporter {
  printsToStdio() { return true }
  onStepBegin(test: TestCase, _result: TestResult, step: TestStep) {
    if (step.category === 'test.step') {
      console.log('  ' + step.title)
      record('browser-steps', { test: test.title, step: step.title })
    }
  }
  onTestBegin(test: TestCase) {
    console.log(`[${test.parent.project()?.name}] ${test.title}`)
  }
  onTestEnd(test: TestCase, result: TestResult) {
    const pos = result.error?.location
    const location = pos && `${pos.file.split('/').pop()}:${pos.line}`
    console.log(' ', result.status, location ?? '', result.duration + ' ms')
    record('browser-results', {
      project: test.parent.project()?.name, title: test.title, status: result.status, duration: result.duration, location,
    })
    if (result.status !== 'passed') {
      const classes = ['Timeout', 'Malformed value', 'strict mode violation', 'Frame load interrupted', 'Page crashed',
        'Target page, context or browser has been closed', 'navigation was interrupted', 'Expected', 'Request failed']
      const category = classes.find(item => result.error?.message?.includes(item))
      if (category) console.error(' ', category)
      for (const line of result.error?.stack?.split('\n') ?? []) {
        const frame = line.match(/tests\/(?:e2e|fixtures|device)\/[\w.-]+\.ts:\d+:\d+/)
        if (frame) console.error(' ', frame[0])
      }
    }
  }
  onError() { console.error('浏览器测试环境异常，已隐藏可能含有敏感信息的原始错误') }
  onEnd(result: FullResult) { console.log('Browser suite', result.status) }
}

