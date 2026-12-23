import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Button } from '@/components/ui'
import { api, useIdentityKey } from '@/app/session'
import { ChoiceKind, type CatalogOption } from '@/gen/device/v1/device_pb'
import type { ModelSummary } from '@/gen/device/v1/shared_pb'
import { deviceRoutes as routes } from './api'
import { target, type Picked } from './model'
import { firstPage, Pager, Result } from './shared'

type Purpose = 'register' | 'filter' | 'edit' | 'bind' | 'replace' | 'batch'
export function modelText(value?: ModelSummary) {
  return value ? [value.code, value.name, value.manufacturer, value.vendorModel, value.hardwareVersion].filter(Boolean).join(' · ') : '未关联'
}
export const optionId = (option: CatalogOption) => option.modelSummary?.modelId ?? option.effectiveType!.typeId
export const optionText = (v: CatalogOption) => [v.effectiveType!.pathNames.join(' / '), v.modelSummary && modelText(v.modelSummary)].filter(Boolean).join(' · ')

type Query = {
  purpose: Purpose; kind: ChoiceKind; items: Picked[]; enabled?: boolean
  params: typeof firstPage & { keyword?: string; pathQuery?: string; parentId?: string; browseChildren?: boolean }
}
function useOptions({ purpose, kind, items, params, enabled = true }: Query) {
  const targets = items.map(target)
  return useQuery({
    enabled,
    queryKey: ['device.v1.DeviceService', ...useIdentityKey(), 'options', purpose, kind, params, JSON.stringify(targets, (_, v) => typeof v === 'bigint' ? String(v) : v)],
    queryFn: async ({ signal }): Promise<{ items: CatalogOption[]; total: bigint }> => {
      switch (purpose) {
        case 'register': return api(routes.listRegistrationOptions, { ...params, kind }, signal)
        case 'filter': return api(routes.listVisibleCatalogFilters, { ...params, kind }, signal)
        case 'edit': return api(routes.listDirectTypeOptions, { ...params, target: targets[0] }, signal)
        case 'bind': return api(routes.listModelBindingOptions, { ...params, target: targets[0] }, signal)
        case 'replace': return api(routes.listModelReplacementOptions, { ...params, target: targets[0] }, signal)
        case 'batch': return api(routes.listBatchBindingOptions, { ...params, items: targets }, signal)
      }
    },
  })
}

export function Choices({ purpose, model = false, items = [], selected, choose }: {
  purpose: Purpose; model?: boolean; items?: Picked[]; selected?: { id: string; label: string }
  choose(option?: CatalogOption): void
}) {
  const [keyword, set] = useState('')
  const [path, setPath] = useState('')
  const [paging, page] = useState(firstPage)
  const kind = model ? ChoiceKind.MODEL : ChoiceKind.TYPE
  const name = model ? '设备型号' : '设备类型'
  const [browsing, toggle] = useState(false)
  const [trail, visit] = useState<CatalogOption[]>([])
  const [level, change] = useState(firstPage)
  const parent = trail.at(-1)
  const parentId = parent?.effectiveType?.typeId
  const query = useOptions({ purpose, kind, items, params: {
    ...paging, keyword: model ? keyword.trim() || undefined : undefined,
    pathQuery: (model ? path : keyword).trim() || undefined, parentId: model ? parentId : undefined,
  } })
  const tree = useOptions({ purpose, kind, items, params: { ...level, parentId, browseChildren: true }, enabled: browsing })
  const move = (next: CatalogOption[]) => { visit(next); change(firstPage); page(firstPage) }
  return <div className="space-y-2">
    <Button type="button" size="sm" variant="outline" aria-expanded={browsing}
      onClick={() => { if (browsing) move([]); toggle(!browsing) }}>
      {browsing ? '收起并清除路径' : model ? '按类型树筛型号' : '从类型树选择'}
    </Button>
    {browsing && <div className="space-y-2 rounded-lg border p-2">
      <nav className="flex flex-wrap" aria-label={name + '选择路径'}>
        <Button type="button" variant="link" onClick={() => move([])}>全部类型</Button>
        {trail.map((v, i) => <Button key={optionId(v)} type="button" variant="link"
          onClick={() => move(trail.slice(0, i + 1))}> / {v.effectiveType!.name}</Button>)}
      </nav>
      <Result query={tree}>{data => <>
        {!data.items.length && <p className="hint">没有可选下级</p>}
        {data.items.map(v => <div className="flex flex-wrap" key={optionId(v) + optionText(v)}>
          <Button type="button" variant="ghost" aria-label={'进入类型 ' + v.effectiveType!.name}
            className="h-auto max-w-full whitespace-normal break-all" onClick={() => move([...trail, v])}>
            {v.effectiveType!.name} ›
          </Button>
          {!model && <Button type="button" variant="link" aria-label={'选择类型 ' + v.effectiveType!.name} onClick={() => choose(v)}>选此类型</Button>}
        </div>)}
        {(data.total > level.pageSize || level.page > 1) && <Pager {...level} total={data.total} change={v => change({ ...level, ...v })} />}
      </>}</Result>
      {model && parent && <p className="hint">下方仅显示当前类型及下级的型号</p>}
    </div>}
    {model && <label>按类型路径筛选型号<input type="search" autoComplete="off" value={path}
      placeholder="例如 传感器 / 应变传感器" onChange={e => { setPath(e.target.value); page(firstPage) }} /></label>}
    <label>搜索{name}<input type="search" autoComplete="off" value={keyword}
      placeholder={model ? '编码、名称、厂商或厂商型号' : '类型名称或完整路径'}
      onChange={e => { set(e.target.value); page(firstPage) }} /></label>
    <Result query={query}>{data => <>
      <label>{name}<select aria-label={name} value={selected?.id ?? ''} onChange={e => choose(data.items.find(v => optionId(v) === e.target.value))}>
        <option value="">{purpose === 'filter' ? '添加筛选条件' : '请选择'}</option>
        {selected && !data.items.some(v => optionId(v) === selected.id) && <option value={selected.id}>{selected.label}</option>}
        {data.items.map(v => <option key={optionId(v) + optionText(v)} value={optionId(v)}>{optionText(v)}</option>)}
      </select></label>
      {!data.items.length && <p className="hint">没有匹配的可选项</p>}
      {(data.total > paging.pageSize || paging.page > 1) && <Pager {...paging} total={data.total} change={v => page({ ...paging, ...v })} />}
    </>}</Result>
    {selected && <p className="hint">{selected.label}</p>}
  </div>
}
