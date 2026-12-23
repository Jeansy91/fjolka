<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";

  // Five stops from "only what you love" to "never heard of it".
  // The value is stored per device (see lib/discoveryRange.svelte.ts).
  let { value = 2, onchange }: { value?: number; onchange: (value: number) => void } = $props();

  const labels = $derived([m.range_favourites(), m.range_familiar(), m.range_close(), m.range_new(), m.range_uncharted()]);

  // Dragging: local float position (0..4) while a pointer is down on the rail.
  let drag: number | null = $state(null);
  let rail: HTMLDivElement | undefined = $state();
  const shown = $derived(drag ?? value);
  const target = $derived(drag === null ? value : Math.round(drag));

  function posFromEvent(e: PointerEvent): number {
    if (!rail) return value;
    const r = rail.getBoundingClientRect();
    if (r.width === 0) return value;
    const frac = (e.clientX - r.left) / r.width;
    return Math.min(4, Math.max(0, ((frac - 0.1) / 0.8) * 4));
  }

  function onpointerdown(e: PointerEvent) {
    if (e.pointerType === "mouse" && e.button !== 0) return;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    drag = posFromEvent(e);
    e.preventDefault();
  }

  function onpointermove(e: PointerEvent) {
    if (drag === null) return;
    drag = posFromEvent(e);
  }

  function onpointerup(e: PointerEvent) {
    if (drag === null) return;
    const next = Math.round(posFromEvent(e));
    drag = null;
    if (next !== value) onchange(next);
  }

  function oncancel() {
    drag = null;
  }
</script>

<div class="range" role="radiogroup" aria-label={m.discover_range()}>
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="rail"
    class:dragging={drag !== null}
    aria-hidden="true"
    bind:this={rail}
    {onpointerdown}
    {onpointermove}
    {onpointerup}
    onpointercancel={oncancel}
    onlostpointercapture={oncancel}
  >
    <div class="track"></div>
    <div class="fill" style:width={`${shown * 20}%`}></div>
    <div class="marker" style:left={`${10 + shown * 20}%`}></div>
  </div>
  <div class="stops">
    {#each labels as label, i (i)}
      <button
        type="button"
        role="radio"
        aria-checked={i === value}
        class:on={i === target}
        onclick={() => onchange(i)}
        onkeydown={(e) => {
          let next = value;
          if (e.key === "ArrowRight" || e.key === "ArrowUp") next = Math.min(4, value + 1);
          else if (e.key === "ArrowLeft" || e.key === "ArrowDown") next = Math.max(0, value - 1);
          else return;
          e.preventDefault();
          onchange(next);
          (e.currentTarget.parentElement?.children[next] as HTMLElement | undefined)?.focus();
        }}
        tabindex={i === value ? 0 : -1}>{label}</button
      >
    {/each}
  </div>
</div>

<style>
  .range {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .rail {
    position: relative;
    height: 40px;
    cursor: grab;
    touch-action: none;
    user-select: none;
  }
  .rail.dragging {
    cursor: grabbing;
  }
  .track,
  .fill {
    position: absolute;
    top: 17px;
    height: 6px;
    border-radius: 3px;
    left: 10%;
  }
  .track {
    right: 10%;
    background: var(--fj-track);
  }
  .fill {
    background: var(--fj-text);
    transition: width 0.2s;
  }
  .marker {
    position: absolute;
    top: 9px;
    width: 22px;
    height: 22px;
    margin-left: -11px;
    border-radius: 11px;
    background: var(--fj-block);
    box-shadow: 0 0 0 3px var(--fj-text);
    transition: left 0.2s;
  }
  .dragging .marker {
    transform: scale(1.15);
  }
  .dragging .fill,
  .dragging .marker {
    transition: none;
  }
  .stops {
    display: grid;
    grid-template-columns: repeat(5, minmax(0, 1fr));
  }
  button {
    height: 36px;
    border: 0;
    border-radius: 18px;
    background: transparent;
    color: var(--fj-muted);
    font-size: 14px;
    font-weight: 500;
    padding: 0 4px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  button.on {
    background-color: var(--fj-tint);
    color: var(--fj-text);
    font-weight: 700;
  }
  @media (max-width: 720px) {
    button {
      padding: 0;
      font-size: 12px;
      line-height: 1.15;
      white-space: normal;
      height: auto;
      /* tap target of 40px, the visible pill is 36px */
      min-height: 40px;
      border: 2px solid transparent;
      background-clip: padding-box;
      border-radius: 20px;
    }
  }
</style>
