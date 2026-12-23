// @vitest-environment jsdom
import '@testing-library/jest-dom/vitest'
import { act, cleanup, fireEvent, render, renderHook, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import {
  captureFocus, DataList, Empty, FilterBar, lastPage, ListState, Pagination, RecordActions, SelectionBar,
  usePageCorrection, type ListField,
} from '@/components/list'

const observers = new Map<Element, ResizeObserverCallback>()
beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class {
    private target?: Element
    private callback: ResizeObserverCallback
    constructor(callback: ResizeObserverCallback) { this.callback = callback }
    observe(target: Element) { this.target = target; observers.set(target, this.callback) }
    disconnect() { if (this.target) observers.delete(this.target) }
  })
})
afterEach(() => {
  cleanup()
  expect(observers.size).toBe(0)
  vi.unstubAllGlobals()
})
function resize(width: number, index = 0) {
  act(() => [...observers.values()][index]!([{ contentRect: { width } } as ResizeObserverEntry], {} as ResizeObserver))
}

const rows = [{ id: 'one', name: '记录甲' }, { id: 'two', name: '记录乙' }]
type Item = typeof rows[number]
const fields: ListField<Item>[] = [
  { key: 'name', label: '名称', group: '记录', kind: 'identity', render: row => <a href={'#' + row.id}>{row.name}</a> },
  { key: 'state', label: '状态', kind: 'status', render: () => '可用' },
  { key: 'id', label: '编号', group: '记录', kind: 'subtitle', render: row => row.id },
  { key: 'more', label: '备注', kind: 'secondary', render: row => '备注 ' + row.id },
]

function Sample({ canEdit = true, records = rows }: { canEdit?: boolean; records?: Item[] }) {
  return <section className="card">
    <div className="card-header"><h2 className="card-title">记录列表</h2></div>
    <DataList label="记录列表" fields={canEdit ? fields : fields.slice(0, 3)}
      records={records} recordKey={r => r.id}
      selection={canEdit ? r => <input aria-label={'选择 ' + r.id} type="checkbox" /> : undefined}
      actions={canEdit ? r => <RecordActions label={r.id} primary={<button>编辑 {r.id}</button>}
        more={<button>停用 {r.id}</button>} /> : undefined} />
  </section>
}

it('首次测量前无宽表，整页仅用一个观察器，切换时展开、菜单和焦点按键保留', () => {
  const view = render(<Sample />)
  expect(observers.size).toBe(1)
  expect(screen.queryByRole('table')).toBeNull()
  resize(896)
  expect(screen.getAllByRole('columnheader').map(x => x.textContent)).toEqual(['选择', '名称', '状态', '编号', '备注', '操作'])
  expect(screen.getAllByRole('row')).toHaveLength(3)
  resize(640)
  expect(screen.getAllByRole('columnheader').map(x => x.textContent)).toEqual(['选择', '记录', '状态', '操作'])
  expect(screen.queryByText('备注 one')).toBeNull()
  fireEvent.click(screen.getAllByText('更多信息')[0]!)
  fireEvent.click(screen.getByLabelText('更多操作 one'))
  screen.getByText('编辑 one').focus()
  const restore = captureFocus()
  resize(639)
  expect(screen.getByText('编辑 one')).toHaveFocus()
  expect(screen.queryByRole('table')).toBeNull()
  expect(screen.getAllByRole('checkbox')).toHaveLength(2)
  view.rerender(<Sample records={[...rows].reverse()} />)
  const second = within(screen.getAllByRole('listitem')[1]!)
  expect(second.getByText('备注 one')).toBeVisible()
  expect(second.getByText('停用 one')).toBeVisible()
  expect(second.getByText('可用')).toBeVisible()
  view.rerender(<Sample canEdit={false} />)
  restore()
  expect(screen.getByText('记录甲')).toHaveFocus()
  expect(screen.queryByRole('button')).toBeNull()
  expect(screen.queryByText('备注 one')).toBeNull()
  expect(screen.queryByRole('checkbox')).toBeNull()
  view.rerender(<Sample records={rows.slice(1)} />)
  restore()
  expect(screen.getByRole('heading', { name: '记录列表' })).toHaveFocus()
})

it('聚焦的次要字段移入展开行时保持当前记录，返回宽表仍聚焦同一控件', () => {
  render(<DataList label="记录" records={rows} recordKey={r => r.id} fields={[
    fields[0]!, { key: 'changes', label: '变更', kind: 'secondary', render: r =>
      <details open><summary aria-label={'变更 ' + r.id}>变更</summary>资料差异</details> },
  ]} />)
  resize(960)
  screen.getByLabelText('变更 two').focus()
  for (const width of [720, 520, 740, 960]) {
    resize(width)
    expect(screen.getByLabelText('变更 two')).toHaveFocus()
    if (width < 896) expect(screen.queryByLabelText('变更 one')).toBeNull()
  }
})

it('同屏三处记录独立响应，容器重排只替换相应的结构', () => {
  render(<><Sample /><Sample /><Sample /></>)
  resize(960, 0); resize(720, 1); resize(520, 2)
  expect(screen.getAllByRole('table')).toHaveLength(2)
  expect(screen.getAllByRole('list')).toHaveLength(1)
  const field = screen.getAllByLabelText('选择 one')[2]!
  fireEvent.click(field)
  resize(639, 0)
  expect(screen.getAllByRole('list')).toHaveLength(2)
  expect(field).toBeChecked()
  expect(screen.getAllByLabelText('选择 one')[0]).not.toBeChecked()
})

it('无唯一键、标识缺失、字段重名、隐藏重要字段均在开发期失败', () => {
  const sample = (defs: ListField<Item>[], records = rows) => render(
    <DataList label="记录" records={records} fields={defs} recordKey={r => r.id} />)
  expect(() => sample(fields.slice(1))).toThrow('标识')
  expect(() => sample(fields.concat(fields[0]!))).toThrow('字段键')
  expect(() => sample(fields, rows.concat(rows[0]!))).toThrow('记录键')
  expect(() => sample([{ ...fields[0]!, compactDetail: true }])).toThrow('直接展示')
  expect(() => sample([{ ...fields[0]!, width: -1 }])).toThrow('正数列宽')
})

it('分页受控，大整数总数不损失精度，末页越界只校正一次', () => {
  const change = vi.fn()
  expect(lastPage(0n, 20)).toBe(1)
  expect(lastPage(21n, 20)).toBe(2)
  expect(lastPage(99999999999999999999n, 20)).toBe(1_000_000)
  render(<Pagination total={99999999999999999999n} page={5} pageSize={20} change={change} />)
  expect(screen.getByText('共 99999999999999999999 条')).toBeVisible()
  fireEvent.click(screen.getByLabelText('下一页'))
  fireEvent.change(screen.getByLabelText('每页条数'), { target: { value: '50' } })
  expect(change.mock.calls).toEqual([[{ page: 6 }], [{ pageSize: 50, page: 1 }]])
  change.mockClear()
  const hook = renderHook((total?: bigint) => usePageCorrection(5, 20, total, change))
  hook.rerender(23n)
  hook.rerender(undefined)
  hook.rerender(20n)
  expect(change.mock.calls).toEqual([[{ page: 2 }]])
})

it('页码显示当前页与相邻页，点击只请求目标页', () => {
  const change = vi.fn()
  const pager = (page: number) => <Pagination total={215n} page={page} pageSize={20} change={change} />
  const view = render(pager(1))
  expect(screen.getByText('1')).toHaveAttribute('aria-current', 'page')
  expect(screen.getAllByRole('button', { name: /^第 \d+ 页$/ })).toHaveLength(4)
  fireEvent.click(screen.getByLabelText('第 5 页'))
  expect(change.mock.calls).toEqual([[{ page: 5 }]])
  view.rerender(pager(5))
  expect(screen.getByText('5')).toHaveAttribute('aria-current', 'page')
  expect(screen.getByLabelText('第 7 页')).toBeVisible()
  view.rerender(pager(11))
  expect(screen.queryByLabelText('第 12 页')).toBeNull()
  expect(screen.getByLabelText('下一页')).toBeDisabled()
})

it('键盘翻页在加载结束后定位新页码，用户已离开时不抢回焦点', () => {
  const list = (page: number, pending = false) => <>
    <input aria-label="关键词" />
    <ListState pending={pending} refreshing={false}>
      <Pagination total={120n} page={page} pageSize={20} change={vi.fn()} />
    </ListState>
  </>
  const view = render(list(1))
  const fourth = screen.getByLabelText('第 4 页')
  fourth.focus()
  fireEvent.click(fourth, { detail: 0 })
  view.rerender(list(4, true))
  view.rerender(list(4))
  expect(screen.getByText('4')).toHaveFocus()
  fireEvent.click(screen.getByLabelText('下一页'), { detail: 0 })
  view.rerender(list(5, true))
  view.rerender(list(5))
  expect(screen.getByLabelText('下一页')).toHaveFocus()
  fireEvent.click(screen.getByLabelText('下一页'), { detail: 0 })
  view.rerender(list(6, true))
  view.rerender(list(6))
  expect(screen.getByText('第 6 / 6 页')).toHaveFocus()
  fireEvent.click(screen.getByLabelText('上一页'), { detail: 0 })
  view.rerender(list(5, true))
  const search = screen.getByLabelText('关键词')
  search.focus()
  view.rerender(list(5))
  expect(search).toHaveFocus()
  view.rerender(list(2))
  const previous = screen.getByLabelText('上一页')
  previous.focus()
  fireEvent.click(previous, { detail: 0 })
  view.rerender(list(1))
  expect(previous).toBeDisabled()
  expect(screen.getByText('第 1 / 6 页')).toHaveFocus()
})

it('筛选只提交生效操作，锁定条件不可清除，选中条由业务控制', () => {
  const clear = vi.fn(), apply = vi.fn()
  const view = render(<FilterBar search={<input aria-label="搜索" />} onApply={apply} onReset={clear}
    active={[{ label: '目标 A' }, { label: '启用', clear }]} pending extra={<input aria-label="范围" />} />)
  fireEvent.click(screen.getByRole('button', { expanded: false }))
  fireEvent.change(screen.getByLabelText('范围'), { target: { value: '草稿' } })
  fireEvent.click(screen.getByRole('button', { expanded: true }))
  expect(screen.getByLabelText('范围')).toHaveValue('草稿')
  expect(screen.getByText('待查询')).toBeVisible()
  expect(apply).not.toHaveBeenCalled()
  expect(screen.queryByLabelText('清除 目标 A')).toBeNull()
  fireEvent.click(screen.getByLabelText('清除 启用'))
  expect(clear).toHaveBeenCalledOnce()
  const batch = (count: number) => <SelectionBar count={count} pageCount={1} limit={50} onClear={clear} selected="明细">
    <button>撤销</button>
  </SelectionBar>
  view.rerender(batch(50))
  expect(screen.getByText('本页已选 1，共选 50 / 50')).toBeVisible()
  fireEvent.click(screen.getByText('查看已选'))
  expect(screen.getByText('明细')).toBeVisible()
  view.rerender(batch(0))
  expect(screen.queryByRole('button')).toBeNull()
})

it('空数据、无匹配、刷新与读取失败分开呈现', () => {
  const view = render(<DataList label="记录" records={[]} fields={fields} recordKey={r => r.id} />)
  expect(screen.getByText('暂无记录')).toBeVisible()
  view.rerender(<Empty total={0n} filtered />)
  expect(screen.getByText('没有符合条件的记录')).toBeVisible()
  view.rerender(<ListState pending={false} refreshing>当前记录</ListState>)
  expect(screen.getByRole('status')).toHaveTextContent('正在刷新')
  view.rerender(<ListState pending={false} refreshing={false} error="读取失败">当前记录</ListState>)
  expect(screen.queryByText('当前记录')).toBeNull()
  expect(screen.getByText('读取失败')).toBeVisible()
})
