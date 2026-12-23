import { useState } from 'react'
import { Button } from '@/components/ui'
import { PageHeader } from '@/components/layout'
import { ComparisonTable, DataList, FilterBar, ListState, type ListField } from '@/components/list'
import { useQuery } from '@tanstack/react-query'
import { z } from 'zod'
import { useIdentityKey } from '@/app/session'
import type { Extension, ScopeEditorProps } from '@/app/extensions'
import { create } from '@bufbuild/protobuf'
import { ParameterType } from '@/gen/identity/v1/permission_pb'
import { ParametersSchema } from '@/gen/identity/v1/scope_pb'

function Attribute({ definition, value, change }: ScopeEditorProps) {
  const text = value?.value.case === 'stringValue' ? value.value.value : ''
  return <label>{definition.name}<select value={text} onChange={e =>
    change(create(ParametersSchema, { value: { case: 'stringValue', value: e.target.value } }))}>
    <option value="" disabled>请选择属性</option>
    <option value="red">红色</option><option value="blue">蓝色</option>
  </select></label>
}

const response = z.object({ entries: z.array(z.object({ id: z.string(), title: z.string() })).default([]) })
type Entry = z.infer<typeof response>['entries'][number]
const fields: ListField<Entry>[] = [
  { key: 'id', label: '条目编号', kind: 'subtitle', group: '条目', render: item => <code>{item.id}</code> },
  { key: 'title', label: '标题', kind: 'identity', group: '条目', render: item => <strong>{item.title}</strong> },
]

// Fixture only. Each instance owns its search and selection, not another request.
function Embedded({ entries, width }: { entries: Entry[]; width: number }) {
  const [draft, set] = useState('')
  const [keyword, apply] = useState('')
  const [selected, select] = useState<string>()
  const reset = () => { apply(''); set('') }
  return <section aria-label={'内嵌 ' + width} style={{ width, maxWidth: '100%' }}>
    <FilterBar search={<label>按编号查找<input type="search" value={draft} onChange={e => set(e.target.value)} /></label>}
      onApply={() => apply(draft)} pending={draft !== keyword} onReset={reset}
      active={keyword ? [{ label: keyword, clear: reset }] : []} />
    <DataList label="关联条目" records={entries.filter(e => e.id.includes(keyword))} recordKey={e => e.id}
      fields={fields} selection={e => <label>
        <input type="checkbox" aria-label={'选择 ' + e.id} checked={selected === e.id}
          onChange={event => select(event.target.checked ? e.id : undefined)} />
      </label>} />
  </section>
}

function Page() {
  const query = useQuery({
    queryKey: ['sample_b', ...useIdentityKey()],
    queryFn: async ({ signal }) => {
      const result = await fetch('/api/sample_b/v1/entries', {
        signal, credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/protojson' },
      })
      if (!result.ok) throw new Error('读取失败')
      return response.parse(await result.json()).entries
    },
  })
  const [compare, show] = useState(false)
  return <article className="panel">
    <PageHeader title="示例 B · 条目">
      <Button variant="outline" onClick={() => show(!compare)}>检查内嵌列表</Button>
    </PageHeader>
    <ListState pending={query.isPending} refreshing={query.isFetching} error={query.isError && <p role="alert">读取失败</p>}>
      {query.data && <>
        <DataList label="条目" records={query.data} recordKey={e => e.id} fields={fields}
          cardExtra={e => <p>当前条目 · {e.id}</p>} />
        {compare && <>
          {[960, 720, 520].map(width => <Embedded key={width} entries={query.data} width={width} />)}
          <section aria-label="宽表样例" style={{ width: 520, maxWidth: '100%' }}>
            <ComparisonTable label="条目对照">
              <table style={{ width: 980 }}>
                <thead><tr><th>编号</th>{query.data.map(e => <th key={e.id}>{e.id}</th>)}</tr></thead>
                <tbody><tr><th scope="row">标题</th>{query.data.map(e => <td key={e.id}>{e.title}</td>)}</tr></tbody>
              </table>
            </ComparisonTable>
          </section>
        </>}
      </>}
    </ListState>
  </article>
}

export const moduleB: Extension = {
  namespace: 'sample_b', label: '示例 B', anyPermissions: ['sample_b.entry.read'], Page,
  issuers: ['partner_one', 'partner_two'],
  editors: { 'sample_b.attribute': { type: ParameterType.STRING, Component: Attribute } },
}
