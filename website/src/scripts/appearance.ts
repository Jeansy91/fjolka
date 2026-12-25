// Colour theme and brightness: applies, persists and marks the chosen buttons. Any element with
// data-set-theme or data-set-mode works (the header menu and the picker on the landing page).
const THEME_KEY = 'fjolka-site.theme'
const MODE_KEY = 'starlight-theme' // Starlight's key: '' means "follow the system"
const THEMES = ['nordlicht', 'glut', 'fjord']
const root = document.documentElement
const system = matchMedia('(prefers-color-scheme: dark)')

function read(key: string): string {
  try {
    return localStorage.getItem(key) ?? ''
  } catch {
    return ''
  }
}
function write(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {}
}

let theme = root.dataset.siteTheme || 'nordlicht'
const stored = read(MODE_KEY)
let mode = stored === 'light' || stored === 'dark' ? stored : 'auto'

function apply() {
  root.dataset.siteTheme = theme
  root.dataset.theme = mode === 'auto' ? (system.matches ? 'dark' : 'light') : mode
  document.querySelectorAll<HTMLElement>('[data-set-theme]').forEach((b) => b.setAttribute('aria-checked', String(b.dataset.setTheme === theme)))
  document.querySelectorAll<HTMLElement>('[data-set-mode]').forEach((b) => b.setAttribute('aria-checked', String(b.dataset.setMode === mode)))
}

document.addEventListener('click', (e) => {
  const b = (e.target as Element | null)?.closest<HTMLElement>('[data-set-theme], [data-set-mode]')
  if (!b) return
  if (b.dataset.setTheme) {
    theme = b.dataset.setTheme
    write(THEME_KEY, theme)
  } else if (b.dataset.setMode) {
    mode = b.dataset.setMode
    write(MODE_KEY, mode === 'auto' ? '' : mode)
  }
  apply()
})
// Arrow keys inside a radiogroup outside of menus (the landing page picker).
document.addEventListener('keydown', (e) => {
  const b = (e.target as Element | null)?.closest<HTMLElement>('[role="radiogroup"] [data-set-theme]')
  if (!b) return
  const step = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0
  if (!step) return
  e.preventDefault()
  const all = Array.from(b.closest('[role="radiogroup"]')!.querySelectorAll<HTMLElement>('[data-set-theme]'))
  const next = all[(all.indexOf(b) + step + all.length) % all.length]
  next.focus()
  next.click()
})
system.addEventListener('change', apply)
window.addEventListener('storage', (e) => {
  if (e.key === THEME_KEY && THEMES.includes(e.newValue ?? '')) theme = e.newValue!
  else if (e.key === MODE_KEY) mode = e.newValue || 'auto'
  else return
  apply()
})
apply()
