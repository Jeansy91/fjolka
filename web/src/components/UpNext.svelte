<script lang="ts">
  // The upcoming songs. Songs can be reordered by dragging the handle (mouse
  // or touch) or with the arrow keys on it, and removed one by one.
  import { m } from "../lib/paraglide/messages.js";
  import { player } from "../lib/player.svelte";
  import { duration } from "../lib/format";
  import { toast } from "../lib/toast.svelte";
  import Cover from "./Cover.svelte";
  import Icon from "./Icon.svelte";
  import RadioChip from "./RadioChip.svelte";
  import SuggestionChip from "./SuggestionChip.svelte";
  import { reasonText } from "../lib/reasons";

  // `onclose` turns the panel into the floating queue opened from the player.
  let { onclose }: { onclose?: () => void } = $props();

  const LIMIT = 100;
  const items = $derived(
    player.upNext.slice(0, LIMIT).map((track, i) => ({ track, index: player.index + 1 + i, key: player.keys[player.index + 1 + i] })),
  );
  const more = $derived(Math.max(player.upNext.length - LIMIT, 0));

  // Dragging state: which queue index is moving, by how far, and where it would land.
  let drag = $state<{ from: number; dy: number; row: number; to: number } | null>(null);

  function onpointerdown(e: PointerEvent, index: number) {
    if (e.button !== 0) return;
    const li = (e.currentTarget as HTMLElement).closest("li")!;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    drag = { from: index, dy: 0, row: li.offsetHeight, to: index };
    const startY = e.clientY;
    const handle = e.currentTarget as HTMLElement;
    const move = (ev: PointerEvent) => {
      if (!drag) return;
      const dy = ev.clientY - startY;
      const first = player.index + 1;
      const lastIndex = first + items.length - 1;
      drag = { ...drag, dy, to: Math.min(Math.max(drag.from + Math.round(dy / drag.row), first), lastIndex) };
    };
    const up = () => {
      handle.removeEventListener("pointermove", move);
      handle.removeEventListener("pointerup", up);
      handle.removeEventListener("pointercancel", up);
      if (drag && drag.to !== drag.from) player.move(drag.from, drag.to);
      drag = null;
    };
    handle.addEventListener("pointermove", move);
    handle.addEventListener("pointerup", up);
    handle.addEventListener("pointercancel", up);
  }

  function onkeydown(e: KeyboardEvent, index: number, title: string) {
    const to = e.key === "ArrowUp" ? index - 1 : e.key === "ArrowDown" ? index + 1 : -1;
    if (to < 0) return;
    e.preventDefault();
    if (to <= player.index || to >= player.queue.length) return;
    player.move(index, to);
    toast.show(m.queue_moved({ title, pos: String(to - player.index) }));
    // The row moved in the DOM; keep the keyboard on its handle.
    requestAnimationFrame(() => document.querySelector<HTMLElement>(`[data-handle="${player.keys[to]}"]`)?.focus());
  }

  // How far a row is shifted while another one is dragged over it.
  function shift(index: number): string | undefined {
    if (!drag) return undefined;
    if (index === drag.from) return `translateY(${drag.dy}px)`;
    if (drag.from < drag.to && index > drag.from && index <= drag.to) return `translateY(${-drag.row}px)`;
    if (drag.from > drag.to && index < drag.from && index >= drag.to) return `translateY(${drag.row}px)`;
    return undefined;
  }
</script>

<aside class="card upnext" class:floating={!!onclose} aria-label={m.queue()}>
  <div class="head">
    <h2>{m.up_next()}</h2>
    <div class="head-actions">
      {#if items.length}
        <button type="button" class="link" onclick={() => player.clearUpcoming()}>{m.queue_clear()}</button>
      {:else if !player.radio}
        <span class="muted small">{m.radio_off()}</span>
      {/if}
      <button
        type="button"
        class="icon-btn shuffle"
        class:on={player.shuffled}
        aria-label={m.shuffle()}
        title={player.shuffled ? m.shuffle_off() : m.shuffle_on()}
        aria-pressed={player.shuffled}
        disabled={!player.current || !!player.radio}
        onclick={() => player.toggleShuffle()}
      >
        <Icon name="shuffle" />
      </button>
      {#if onclose}
        <button type="button" class="icon-btn" aria-label={m.close()} onclick={onclose}><Icon name="close" /></button>
      {/if}
    </div>
  </div>
  <RadioChip />
  {#if items.length === 0}
    <p class="muted">{m.up_next_empty()}</p>
  {:else}
    <ol class:dragging={!!drag}>
      {#each items as { track: t, index, key } (key)}
        {@const sug = player.suggestionAt(index)}
        {@const why = reasonText(sug ?? player.reasonAt(index))}
        <li class:lifted={drag?.from === index} class:suggestion={!!sug} style:transform={shift(index)}>
          <button
            type="button"
            class="handle"
            data-handle={key}
            aria-label={m.queue_move({ title: t.title })}
            onpointerdown={(e) => onpointerdown(e, index)}
            onkeydown={(e) => onkeydown(e, index, t.title)}
          >
            <Icon name="grip" />
          </button>
          <button type="button" class="song" onclick={() => player.playAt(index)}>
            <Cover albumId={t.album.id} hasCover={t.hasCover} rev={t.coverRev} size="44px" radius="10px" />
            <span class="meta">
              <span class="head">
                <span class="title">{t.title}</span>
                {#if sug}<SuggestionChip />{/if}
              </span>
              <span class="muted small">{t.artist.name}</span>
              {#if why}<span class="why">{why}</span>{/if}
            </span>
            <span class="muted small num">{duration(t.durationMs)}</span>
          </button>
          <button type="button" class="remove" aria-label={m.queue_remove({ title: t.title })} onclick={() => player.remove(index)}>
            <Icon name="close" size={16} />
          </button>
        </li>
      {/each}
    </ol>
    {#if more}<p class="muted small">+ {more}</p>{/if}
  {/if}
</aside>

<style>
  .upnext {
    border-radius: 24px;
    padding: 22px 16px 22px 22px;
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
    align-self: start;
    position: sticky;
    top: calc(var(--fj-header-h) + 28px);
    max-height: calc(100vh - var(--fj-header-h) - var(--fj-player-h) - 56px);
    overflow-y: auto;
  }
  .floating {
    position: fixed;
    top: auto;
    right: 16px;
    bottom: calc(var(--fj-player-h) + 12px);
    width: min(420px, calc(100vw - 32px));
    max-height: min(640px, calc(100vh - var(--fj-player-h) - var(--fj-header-h) - 24px));
    z-index: 40;
    box-shadow: 0 24px 60px -20px rgb(0 0 0 / 0.4);
  }
  .head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
  }
  .head-actions {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .shuffle.on {
    background: var(--fj-tint);
  }
  .shuffle:disabled {
    opacity: 0.4;
    cursor: default;
  }
  h2 {
    font-size: 18px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  .small {
    font-size: 13px;
  }
  p {
    margin: 0;
  }
  .link {
    border: 0;
    background: transparent;
    font-size: 14px;
    font-weight: 600;
    color: var(--fj-muted);
    height: 44px;
    padding: 0 8px;
    border-radius: 22px;
  }
  .link:hover {
    color: var(--fj-text);
  }
  ol {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    align-items: center;
    gap: 2px;
    border-radius: 14px;
    background: var(--fj-surface);
  }
  li.suggestion {
    background: color-mix(in srgb, var(--fj-alt-tint) 70%, transparent);
  }
  li.suggestion .song:hover {
    background: var(--fj-alt-tint);
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  ol.dragging li {
    transition: transform 0.15s ease;
  }
  ol.dragging li.lifted {
    transition: none;
    position: relative;
    z-index: 1;
    box-shadow: 0 10px 30px -12px rgb(0 0 0 / 0.35);
  }
  .handle,
  .remove {
    width: 32px;
    height: 44px;
    flex-shrink: 0;
    border: 0;
    border-radius: 10px;
    background: transparent;
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .handle {
    cursor: grab;
    touch-action: none;
  }
  .lifted .handle {
    cursor: grabbing;
  }
  .remove {
    width: 40px;
    opacity: 0;
  }
  li:hover .remove,
  .remove:focus-visible {
    opacity: 1;
  }
  @media (hover: none) {
    .remove {
      opacity: 1;
    }
  }
  .handle:hover,
  .remove:hover {
    color: var(--fj-text);
    background: var(--fj-bg);
  }
  .song {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 58px;
    padding: 6px;
    border: 0;
    border-radius: 14px;
    background: transparent;
    text-align: left;
  }
  .song:hover {
    background: var(--fj-tint);
  }
  .meta {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .title {
    font-size: 15px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .why {
    font-size: 12px;
    line-height: 1.3;
    color: var(--fj-muted);
    opacity: 0.9;
  }
  .meta .muted {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .why {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
  }
</style>
