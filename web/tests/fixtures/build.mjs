import { resolve } from 'node:path'
import { build } from 'vite'

const [, , selection, output] = process.argv
if (!['a', 'b', 'both', 'retired'].includes(selection) || !output) {
  throw new Error('Usage: node tests/fixtures/build.mjs a|b|both|retired <output-directory>')
}
const entry = ['both', 'retired'].includes(selection) ? selection + '.tsx' : selection + '/entry.tsx'
await build({
  plugins: [{
    name: 'fixture-entry',
    transformIndexHtml: {
      order: 'pre',
      handler(html) {
        if (!html.includes('/src/main.tsx')) throw new Error('Missing entry')
        return html.replace('/src/main.tsx', '/tests/fixtures/' + entry)
      },
    },
  }],
  build: { outDir: resolve(output), emptyOutDir: false },
})
