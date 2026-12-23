const focusable = 'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), summary'
const recordParts = '[data-record-key], [data-details-for]'

export function owningRecord(el: Element | null) {
  const part = el?.closest<HTMLElement>(recordParts)
  return part?.dataset.recordKey ?? part?.dataset.detailsFor
}

// Retain only the owning list, stable record key and action. Never use a row index.
export function captureFocus() {
  const trigger = document.activeElement instanceof HTMLElement ? document.activeElement : null
  const list = trigger?.closest<HTMLElement>('[data-list-mode]')
  const title = list?.closest('.card')?.querySelector<HTMLElement>('.card-header .card-title')
    ?? list?.closest('main')?.querySelector<HTMLElement>('h1')
  const key = owningRecord(trigger)
  const action = trigger?.closest<HTMLElement>('[data-action]')?.dataset.action
  const label = trigger?.getAttribute('aria-label') || trigger?.textContent
  return () => {
    if (trigger?.isConnected && !trigger.matches(':disabled')) {
      trigger.focus()
      if (document.activeElement === trigger) return
    }
    if (!list || (!list.isConnected && !title?.isConnected)) return
    const parts = list.isConnected ? Array.from(list.querySelectorAll<HTMLElement>(recordParts))
      .filter(el => owningRecord(el) === key && el.closest('[data-list-mode]') === list) : []
    const same = parts[0]
    const target = parts.flatMap(part => Array.from(part.querySelectorAll<HTMLElement>(focusable))).find(el =>
      (el.getAttribute('aria-label') || el.textContent) === label &&
      el.closest<HTMLElement>('[data-action]')?.dataset.action === action)
    const detail = same && (same.querySelector<HTMLElement>('[data-action="detail"] a') ?? same.querySelector<HTMLElement>('a[href]'))
    const next = target || detail || title || list
    if (next === title) next.tabIndex = -1
    next.focus()
  }
}
