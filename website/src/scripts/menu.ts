// Keyboard and pointer behaviour for the custom menus (see SiteMenu.astro).
const ITEMS = '[role^="menuitem"]'

function parts(menu: Element) {
  return {
    btn: menu.querySelector<HTMLButtonElement>('.site-menu-btn')!,
    list: menu.querySelector<HTMLElement>('.site-menu-list')!,
  }
}
const items = (menu: Element) => Array.from(menu.querySelectorAll<HTMLElement>(ITEMS))

function close(menu: Element, refocus = false) {
  const { btn, list } = parts(menu)
  list.hidden = true
  btn.setAttribute('aria-expanded', 'false')
  if (refocus) btn.focus()
}
function closeAll(except?: Element | null) {
  document.querySelectorAll('[data-site-menu]').forEach((m) => {
    if (m !== except && !parts(m).list.hidden) close(m)
  })
}
function open(menu: Element, focus: 'checked' | 'first' | 'last' | null = 'checked') {
  closeAll(menu)
  const { btn, list } = parts(menu)
  list.hidden = false
  btn.setAttribute('aria-expanded', 'true')
  const all = items(menu)
  const target =
    focus === 'last' ? all[all.length - 1] : focus === 'first' ? all[0] : (all.find((i) => i.getAttribute('aria-checked') === 'true') ?? all[0])
  target?.focus()
}

document.addEventListener('click', (e) => {
  const t = e.target as Element
  const menu = t.closest('[data-site-menu]')
  closeAll(menu)
  if (!menu) return
  if (t.closest('.site-menu-btn')) {
    if (parts(menu).list.hidden) open(menu, e.detail === 0 ? 'checked' : null)
    else close(menu)
  } else if (t.closest(ITEMS)) {
    const item = t.closest<HTMLElement>(ITEMS)!
    menu.dispatchEvent(new CustomEvent('site-menu-select', { bubbles: true, detail: item.dataset.value }))
    // Links navigate on their own; buttons just close the list.
    close(menu, item.tagName !== 'A')
  }
})

document.addEventListener('keydown', (e) => {
  const t = e.target as HTMLElement
  const menu = t.closest('[data-site-menu]')
  if (!menu) return
  const { btn, list } = parts(menu)
  if (t === btn) {
    if (e.key === 'ArrowDown') (e.preventDefault(), open(menu, 'first'))
    else if (e.key === 'ArrowUp') (e.preventDefault(), open(menu, 'last'))
    else if (e.key === 'Escape') close(menu)
    return
  }
  if (list.hidden || !list.contains(t)) return
  const all = items(menu)
  const i = all.indexOf(t)
  const go = (n: number) => (e.preventDefault(), all[(n + all.length) % all.length]?.focus())
  if (e.key === 'ArrowDown') go(i + 1)
  else if (e.key === 'ArrowUp') go(i - 1)
  else if (e.key === 'Home') go(0)
  else if (e.key === 'End') go(all.length - 1)
  else if (e.key === 'Escape') (e.preventDefault(), close(menu, true))
  else if (e.key === 'Tab') close(menu)
  else if (e.key === ' ') (e.preventDefault(), t.click())
})
