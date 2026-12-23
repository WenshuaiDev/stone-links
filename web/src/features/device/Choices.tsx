import { useState } from 'react'
import { IconChevronRight, IconHierarchy } from '@tabler/icons-react'
import { useQuery } from '@tanstack/react-query'
import { Button } from '@/components/ui'
import { api, useIdentityKey } from '@/app/session'
import { ChoiceKind, type CatalogOption } from '@/gen/device/v1/device_pb'
import type { ModelSummary } from '@/gen/device/v1/shared_pb'
import { deviceRoutes as routes } from './api'
import { target, type Picked } from './model'
import { firstPage, Pager, Result } from './shared'

type Purpose = 'register' | 'filter' | 'edit' | 'bind' | 'replace' | 'batch'
export function modelText(value?: ModelSummary, displayedManufacturer?: string) {
  if (!value) return '未关联'
  const manufacturer = value.manufacturer === displayedManufacturer ? undefined : value.manufacturer
  return [value.code, value.name, manufacturer, value.vendorModel, value.hardwareVersion].filter(Boolean).join(' · ')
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
  return <div className="d-flex flex-column gap-2">
    <Button type="button" size="sm" variant="outline" className="align-self-start" aria-expanded={browsing}
      onClick={() => { if (browsing) move([]); toggle(!browsing) }}>
      <IconHierarchy className="icon" aria-hidden />
      {browsing ? '收起并清除路径' : model ? '按类型树筛型号' : '从类型树选择'}
    </Button>
    {browsing && <div className="card card-body gap-2">
      <nav aria-label={name + '选择路径'}>
        <ol className="breadcrumb align-items-center">
          <li className="breadcrumb-item"><Button className="p-0" variant="link" onClick={() => move([])}>全部类型</Button></li>
          {trail.map((v, i) => <li className="breadcrumb-item" key={optionId(v)}>
            <Button className="p-0" variant="link" onClick={() => move(trail.slice(0, i + 1))}>{v.effectiveType!.name}</Button>
          </li>)}
        </ol>
      </nav>
      <Result query={tree}>{data => <>
        {!data.items.length && <p className="text-secondary">没有可选下级</p>}
        <ul className="list-group list-group-flush list-group-sm">
          {data.items.map(v => <li className="list-group-item d-flex flex-wrap align-items-center justify-content-between" key={optionId(v) + optionText(v)}>
            <Button variant="ghost" aria-label={'进入类型 ' + v.effectiveType!.name} onClick={() => move([...trail, v])}>
              {v.effectiveType!.name}<IconChevronRight className="icon ms-1 me-0" aria-hidden />
            </Button>
            {!model && <Button variant="link" aria-label={'选择类型 ' + v.effectiveType!.name} onClick={() => choose(v)}>选此类型</Button>}
          </li>)}
        </ul>
        {(data.total > level.pageSize || level.page > 1) && <Pager {...level} total={data.total} change={v => change({ ...level, ...v })} />}
      </>}</Result>
      {model && parent && <p className="text-secondary">包含下级类型</p>}
    </div>}
    {model && <label className="d-block">
      <span className="form-label">按类型路径筛选型号</span>
      <input className="form-control" type="search" autoComplete="off" value={path}
        placeholder="例如 传感器 / 应变传感器" onChange={e => { setPath(e.target.value); page(firstPage) }} />
    </label>}
    <label className="d-block">
      <span className="form-label">搜索{name}</span>
      <input className="form-control" type="search" autoComplete="off" value={keyword}
        placeholder={model ? '编码、名称、厂商或厂商型号' : '类型名称或完整路径'}
        onChange={e => { set(e.target.value); page(firstPage) }} />
    </label>
    <Result query={query}>{data => <>
      <label className="d-block">
        <span className="form-label">{name}</span>
        <select className="form-select" aria-label={name} value={selected?.id ?? ''} onChange={e => choose(data.items.find(v => optionId(v) === e.target.value))}>
          <option value="">{purpose === 'filter' ? '添加筛选条件' : '请选择'}</option>
          {selected && !data.items.some(v => optionId(v) === selected.id) && <option value={selected.id}>{selected.label}</option>}
          {data.items.map(v => <option key={optionId(v) + optionText(v)} value={optionId(v)}>{optionText(v)}</option>)}
        </select>
      </label>
      {!data.items.length && <p className="text-secondary">没有匹配的可选项</p>}
      {(data.total > paging.pageSize || paging.page > 1) && <Pager {...paging} total={data.total} change={v => page({ ...paging, ...v })} />}
    </>}</Result>
    {selected && <p className="text-secondary">{selected.label}</p>}
  </div>
}
