import { readFileSync, readdirSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import ts from 'typescript'
import { expect, it } from 'vitest'

const root = resolve('src')
const libraries = new Set([
  '@bufbuild/protobuf', '@hookform/resolvers', '@radix-ui/react-dialog', '@radix-ui/react-slot',
  '@tanstack/react-query', '@tanstack/react-router', 'class-variance-authority', 'clsx', '@tabler/icons-react', '@tabler/core',
  'react', 'react-dom', 'react-hook-form', 'tailwind-merge', 'zod',
])

// Parse source before TypeScript erases type-only imports and Vite expands glob
// imports. The same checker runs against in-memory violations and production.
function dependencies(file: string, content: string, edge?: (path: string) => void) {
  const tree = ts.createSourceFile(file, content, ts.ScriptTarget.Latest, true)
  const invalid: string[] = []
  function inspect(target?: ts.Node) {
    if (!target || !ts.isStringLiteralLike(target)) {
      invalid.push('nonliteral')
      return
    }
    const path = target.text
    edge?.(path)
    if (path.startsWith('.') || path.startsWith('@/')) {
      const absolute = path.startsWith('@/') ? resolve(root, path.slice(2)) : resolve(dirname(file), path)
      const local = relative(root, absolute)
      if (local.startsWith('..') || dirname(local).split('/').some(d => ['fixtures', 'tests', 'extensions', 'node_modules'].includes(d))) invalid.push(path)
      return
    }
    const name = path.split('/').slice(0, path.startsWith('@') ? 2 : 1).join('/')
    if (!libraries.has(name) || path.includes('..')) invalid.push(path)
  }
  function visit(node: ts.Node) {
    if (ts.isImportDeclaration(node)) inspect(node.moduleSpecifier)
    if (ts.isExportDeclaration(node) && node.moduleSpecifier) inspect(node.moduleSpecifier)
    if (ts.isImportTypeNode(node)) inspect(ts.isLiteralTypeNode(node.argument) ? node.argument.literal : node.argument)
    if (ts.isExternalModuleReference(node)) inspect(node.expression)
    if (ts.isCallExpression(node) && (node.expression.kind === ts.SyntaxKind.ImportKeyword ||
      ts.isIdentifier(node.expression) && node.expression.text === 'require')) inspect(node.arguments[0])
    if (ts.isPropertyAccessExpression(node) && ts.isMetaProperty(node.expression) &&
        node.name.text.startsWith('glob')) invalid.push('glob')
    if (ts.isElementAccessExpression(node) && ts.isMetaProperty(node.expression)) invalid.push('dynamic-meta')
    ts.forEachChild(node, visit)
  }
  visit(tree)
  return invalid
}

it('D05 · 解析基础源码与生成文件的 TS 依赖', () => {
  const files = readdirSync(root, { recursive: true, encoding: 'utf8' }).filter(file => /\.[cm]?[jt]sx?$/.test(file))
  expect(files).toContain('main.tsx')
  for (const file of files) {
    const path = join(root, file)
    expect(dependencies(path, readFileSync(path, 'utf8')), file).toEqual([])
  }
})

it('D05 · 类型导入、重导出、动态导入和目录扫描的逆向依赖都必须失败', () => {
  const file = join(root, 'lib', 'probe.ts')
  const path = '../../tests/fixtures/x'
  for (const source of [
    'import type { T } from "' + path + '"', 'export type { T } from "' + path + '"',
    'type T = import("' + path + '").Secret', 'import("' + path + '")', 'import(variable)',
    'import.meta.' + 'glob("../../**/*")', 'import x from "@/../tests/fixtures/x"',
    'import probe from "outside-package"', 'const o = require("' + path + '")',
  ]) expect(dependencies(file, source), source).toHaveLength(1)
  expect(dependencies(file, 'import type { Client } from "@/lib/client"')).toEqual([])
})

// Check every edge from each public entry, including type-only re-exports,
// dynamic imports and indirect dependencies through local utility functions.
function publicViolations(sources: Map<string, string>) {
  const bad = new Set<string>()
  const visited = new Set<string>()
  function walk(file: string) {
    if (visited.has(file)) return
    visited.add(file)
    const invalid = dependencies(file, sources.get(file)!, spec => {
      if (!spec.startsWith('.') && !spec.startsWith('@/')) {
        if (/^@(?:bufbuild|tanstack)\//.test(spec)) bad.add(spec)
        return
      }
      if (spec.endsWith('.css')) return
      const path = spec.startsWith('@/') ? resolve(root, spec.slice(2)) : resolve(dirname(file), spec)
      const target = ['', '.tsx', '.ts', '/index.ts', '/index.tsx'].map(ext => path + ext).find(f => sources.has(f))
      if (!target || !/^(components\/(ui|layout|list)\/|lib\/)/.test(relative(root, target))) bad.add(spec)
      else walk(target)
    })
    invalid.forEach(path => bad.add(path))
  }
  for (const file of sources.keys()) if (/^components\/(ui|layout|list)\//.test(relative(root, file))) walk(file)
  return [...bad]
}

it('公共控件、布局和列表不依赖业务、会话或协议', () => {
  const files = readdirSync(root, { recursive: true, encoding: 'utf8' }).filter(f => /\.tsx?$/.test(f))
  expect(publicViolations(new Map(files.map(f => [join(root, f), readFileSync(join(root, f), 'utf8')])))).toEqual([])
  for (const path of ['@/app/session', '@/features/users/actions', '@/gen/identity/v1/user_pb', '@bufbuild/protobuf/wkt']) {
    expect(publicViolations(new Map([
      [join(root, 'components/list/index.ts'), "export * from '@/lib/other'"],
      [join(root, 'lib/other.ts'), 'import type { A } from "' + path + '"'],
    ]))).toContain(path)
  }
})

it('Tabler · 业务页面和公共组件的原生控件沿用组件库样式', () => {
  const classes = new Map([
    ['input', /\bform-(control|check-input|range)\b/],
    ['textarea', /\bform-control\b/],
    ['select', /\bform-select\b/],
    ['button', /\b(btn|input-group-link|nav-link|navbar-toggler|page-link|dropdown-item|list-group-item-action)\b/],
    ['table', /\btable\b/],
    ['summary', /\baccordion-button\b/],
  ])
  const violations: string[] = []
  for (const file of readdirSync(root, { recursive: true, encoding: 'utf8' }).filter(f => f.endsWith('.tsx'))) {
    const source = ts.createSourceFile(file, readFileSync(join(root, file), 'utf8'), ts.ScriptTarget.Latest, true)
    function inspect(node: ts.Node) {
      if (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) {
        const tag = node.tagName.getText()
        const rule = classes.get(tag)
        const attr = (name: string) => node.attributes.properties.find(p => ts.isJsxAttribute(p) && p.name.getText() === name)
        if (rule && attr('type')?.getText() !== 'type="hidden"' && !rule.test(attr('className')?.getText() ?? '')) {
          violations.push(file + ':' + (source.getLineAndCharacterOfPosition(node.getStart()).line + 1) + ' ' + tag)
        }
      }
      ts.forEachChild(node, inspect)
    }
    inspect(source)
  }
  expect(violations).toEqual([])
})
