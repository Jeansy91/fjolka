// The discovery range of the app (web/src/components/discover/DiscoveryRange.svelte) without
// Svelte: same geometry (web/src/lib/rangeMap.ts, imported as is), same gestures and keys.
import { CENTER, MAP_HEIGHT, dots, positionAt, radiusAt, stopAt, type Dot } from '../../../web/src/lib/rangeMap'

const NS = 'http://www.w3.org/2000/svg'
// A press becomes a drag once it has moved this far; below that it is a tap.
const TAP_SLOP = 6

function el(name: string, attrs: Record<string, string | number>): SVGElement {
  const e = document.createElementNS(NS, name)
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v))
  return e
}

function init(root: HTMLElement) {
  const map = root.querySelector<HTMLElement>('[role="slider"]')!
  const labels: string[] = JSON.parse(root.dataset.labels!)
  const lines: string[] = JSON.parse(root.dataset.lines!)
  const now = root.querySelector<HTMLElement>('[data-now]')!
  const why = root.querySelector<HTMLElement>('[data-why]')!
  const lists = root.querySelectorAll<HTMLElement>('[data-stop]')

  let value = 2
  let width = 0
  let press: { id: number; x: number; y: number } | null = null
  let drag: number | null = null
  let disc: SVGElement | null = null
  let songs: { dot: Dot; node: SVGElement }[] = []

  function paint() {
    const shown = drag ?? value
    const target = Math.round(shown)
    const radius = radiusAt(shown, width)
    disc?.setAttribute('r', String(radius))
    for (const s of songs) s.node.classList.toggle('in', s.dot.d < radius)
    map.setAttribute('aria-valuenow', String(target))
    map.setAttribute('aria-valuetext', `${labels[target]}. ${lines[target]}`)
    now.textContent = labels[target]
    why.textContent = lines[target]
    lists.forEach((l) => (l.hidden = Number(l.dataset.stop) !== target))
  }

  function draw() {
    width = map.clientWidth
    if (!width) return
    const svg = el('svg', { width, height: MAP_HEIGHT, viewBox: `0 0 ${width} ${MAP_HEIGHT}`, 'aria-hidden': 'true' })
    disc = el('circle', { class: 'disc', cx: CENTER.x, cy: CENTER.y, r: 0 })
    svg.append(disc)
    for (const i of [0, 1, 2, 3]) svg.append(el('circle', { class: 'ring', cx: CENTER.x, cy: CENTER.y, r: radiusAt(i, width) }))
    songs = dots(width).map((dot) => ({ dot, node: el('circle', { class: 'song', cx: dot.x, cy: dot.y, r: dot.r }) }))
    svg.append(...songs.map((s) => s.node))
    svg.append(el('circle', { class: 'you', cx: CENTER.x, cy: CENTER.y, r: 13 }))
    const text = el('text', { x: CENTER.x, y: CENTER.y + 4.5 })
    text.textContent = map.dataset.you ?? ''
    svg.append(text)
    map.replaceChildren(svg)
    paint()
  }

  const point = (e: PointerEvent) => {
    const r = map.getBoundingClientRect()
    return { x: e.clientX - r.left, y: e.clientY - r.top }
  }
  const moved = (e: PointerEvent) => press !== null && Math.hypot(e.clientX - press.x, e.clientY - press.y) >= TAP_SLOP
  const cancel = () => {
    press = null
    drag = null
    map.classList.remove('dragging')
    paint()
  }

  map.addEventListener('pointerdown', (e) => {
    if (e.pointerType === 'mouse' && e.button !== 0) return
    map.setPointerCapture(e.pointerId)
    press = { id: e.pointerId, x: e.clientX, y: e.clientY }
    drag = null
  })
  map.addEventListener('pointermove', (e) => {
    if (press?.id !== e.pointerId || (drag === null && !moved(e))) return
    drag = positionAt(point(e).x, width)
    map.classList.add('dragging')
    paint()
  })
  map.addEventListener('pointerup', (e) => {
    if (press?.id !== e.pointerId) return
    const { x, y } = point(e)
    value = drag !== null || moved(e) ? Math.round(positionAt(x, width)) : stopAt(x, y, width)
    cancel()
  })
  map.addEventListener('pointercancel', cancel)
  map.addEventListener('lostpointercapture', () => press && cancel())
  map.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowRight' || e.key === 'ArrowUp') value = Math.min(4, value + 1)
    else if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') value = Math.max(0, value - 1)
    else if (e.key === 'Home') value = 0
    else if (e.key === 'End') value = 4
    else return
    e.preventDefault()
    paint()
  })

  new ResizeObserver(() => {
    if (map.clientWidth !== width) draw()
  }).observe(map)
  draw()
}

document.querySelectorAll<HTMLElement>('[data-range]').forEach(init)
