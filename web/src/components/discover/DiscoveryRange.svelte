<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import { CENTER, MAP_HEIGHT, dots, positionAt, radiusAt, stopAt } from "../../lib/rangeMap";

  // Five stops from "only what you love" to "never heard of it", drawn as a map
  // with "you" at the left: the disc reaches as far as the chosen stop.
  // The value is stored per device (see lib/discoveryRange.svelte.ts).
  let { value = 2, onchange }: { value?: number; onchange: (value: number) => void } = $props();

  const labels = $derived([m.range_favourites(), m.range_familiar(), m.range_close(), m.range_new(), m.range_uncharted()]);
  const lines = $derived([
    m.range_why_favourites(),
    m.range_why_familiar(),
    m.range_why_close(),
    m.range_why_new(),
    m.range_why_uncharted(),
  ]);

  // A press becomes a drag once it has moved this far; below that it is a tap.
  const TAP_SLOP = 6;

  let press: { id: number; x: number; y: number } | null = null;
  // Dragging: local float position (0..4) that the edge of the disc follows.
  let drag: number | null = $state(null);
  const shown = $derived(drag ?? value);
  const target = $derived(Math.round(shown));

  // Drawn at 1:1 in the measured width, so nothing scales or gets cropped.
  let width = $state(0);
  const songs = $derived(dots(width));
  const radius = $derived(radiusAt(shown, width));

  function point(e: PointerEvent) {
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  }

  function moved(e: PointerEvent): boolean {
    return press !== null && Math.hypot(e.clientX - press.x, e.clientY - press.y) >= TAP_SLOP;
  }

  function onpointerdown(e: PointerEvent) {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    press = { id: e.pointerId, x: e.clientX, y: e.clientY };
    drag = null;
  }

  function onpointermove(e: PointerEvent) {
    if (press?.id !== e.pointerId) return;
    if (drag === null && !moved(e)) return;
    drag = positionAt(point(e).x, width);
  }

  function onpointerup(e: PointerEvent) {
    if (press?.id !== e.pointerId) return;
    const { x, y } = point(e);
    const next = drag !== null || moved(e) ? Math.round(positionAt(x, width)) : stopAt(x, y, width);
    oncancel();
    choose(next);
  }

  function oncancel() {
    press = null;
    drag = null;
  }

  function choose(next: number) {
    if (next !== value) onchange(next);
  }

  function onkeydown(e: KeyboardEvent) {
    let next: number;
    if (e.key === "ArrowRight" || e.key === "ArrowUp") next = Math.min(4, value + 1);
    else if (e.key === "ArrowLeft" || e.key === "ArrowDown") next = Math.max(0, value - 1);
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = 4;
    else return;
    e.preventDefault();
    choose(next);
  }
</script>

<div class="range">
  <div
    class="map"
    class:dragging={drag !== null}
    role="slider"
    tabindex="0"
    aria-label={m.discover_range()}
    aria-valuemin="0"
    aria-valuemax="4"
    aria-valuenow={target}
    aria-valuetext={labels[target]}
    bind:clientWidth={width}
    style:height={`${MAP_HEIGHT}px`}
    {onpointerdown}
    {onpointermove}
    {onpointerup}
    onpointercancel={oncancel}
    onlostpointercapture={oncancel}
    {onkeydown}
  >
    {#if width > 0}
      <svg {width} height={MAP_HEIGHT} viewBox={`0 0 ${width} ${MAP_HEIGHT}`} aria-hidden="true">
        <circle class="disc" cx={CENTER.x} cy={CENTER.y} r={radius} />
        {#each [0, 1, 2, 3] as i (i)}
          <circle class="ring" cx={CENTER.x} cy={CENTER.y} r={radiusAt(i, width)} />
        {/each}
        {#each songs as song, i (i)}
          <circle class="song" class:in={song.d < radius} cx={song.x} cy={song.y} r={song.r} />
        {/each}
        <circle class="you" cx={CENTER.x} cy={CENTER.y} r="13" />
        <text x={CENTER.x} y={CENTER.y + 4.5}>{m.range_you()}</text>
      </svg>
    {/if}
  </div>
  <div class="ends muted">
    <span>{labels[0]}</span>
    <span>{labels[4]}</span>
  </div>
  <div class="now">{labels[target]}</div>
  <div class="why muted">{lines[target]}</div>
</div>

<style>
  .range {
    display: flex;
    flex-direction: column;
  }
  .map {
    overflow: hidden;
    border-radius: 18px;
    background: var(--fj-track);
    cursor: grab;
    /* A finger on the map can still scroll the page up and down. */
    touch-action: pan-y;
    user-select: none;
    -webkit-user-select: none;
  }
  .map.dragging {
    cursor: grabbing;
  }
  svg {
    display: block;
    pointer-events: none;
  }
  .disc {
    fill: var(--fj-block);
    transition: r 0.2s;
  }
  .ring {
    fill: none;
    stroke: var(--fj-surface);
    stroke-width: 2px;
  }
  .song {
    fill: var(--fj-muted);
    opacity: 0.35;
    transition:
      fill 0.2s,
      opacity 0.2s;
  }
  .song.in {
    fill: var(--fj-on-block);
    opacity: 1;
  }
  .you {
    fill: var(--fj-on-block);
  }
  text {
    fill: var(--fj-block);
    font-size: 13px;
    font-weight: 700;
    text-anchor: middle;
  }
  .dragging .disc,
  .dragging .song {
    transition: none;
  }
  @media (prefers-reduced-motion: reduce) {
    .disc,
    .song {
      transition: none;
    }
  }
  .ends {
    display: flex;
    justify-content: space-between;
    margin-top: 8px;
    font-size: 13px;
    font-weight: 500;
  }
  .now {
    margin-top: 16px;
    font-size: 20px;
    font-weight: 700;
    letter-spacing: -0.015em;
  }
</style>
