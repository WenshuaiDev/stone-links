import { DataList, ListState } from '@/components/list'
import { PageHeader } from '@/components/layout'
import { useQuery } from '@tanstack/react-query'
import { z } from 'zod'
import { useIdentityKey } from '@/app/session'
import type { Extension } from '@/app/extensions'

const response = z.object({ records: z.array(z.object({ id: z.string(), name: z.string() })).default([]) })
function Page() {
  const query = useQuery({
    queryKey: ['sample_a', ...useIdentityKey()],
    queryFn: async ({ signal }) => {
      const result = await fetch('/api/sample_a/v1/records', {
        signal, credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/protojson' },
      })
      if (!result.ok) throw new Error('读取失败')
      return response.parse(await result.json()).records
    },
  })
  return <article className="panel">
    <PageHeader title="示例 A · 记录" />
    <ListState pending={query.isPending} refreshing={query.isFetching} error={query.isError && <p role="alert">读取失败</p>}>
      <DataList label="记录" records={query.data ?? []} recordKey={item => item.id} fields={[
        { key: 'id', label: '编号', kind: 'identity', render: item => item.id },
        { key: 'name', label: '名称', render: item => item.name },
      ]} />
    </ListState>
  </article>
}

export const moduleA: Extension = {
  namespace: 'sample_a', label: '示例 A', anyPermissions: ['sample_a.record.read'], Page,
  issuers: ['partner_one', 'partner_two'],
}
