<script lang="ts">
  // The whole queue in play order, like a playlist. Upcoming songs can be reordered by dragging the handle (mouse
  // or touch) or with the arrow keys on it, and removed one by one.
  import { m } from "../../lib/paraglide/messages.js";
  import { player } from "../../lib/player.svelte";
  import { duration } from "../../lib/format";
  import { toast } from "../../lib/toast.svelte";
  import Cover from "../library/Cover.svelte";
  import Icon from "../ui/Icon.svelte";
  import TrackMenu from "../library/TrackMenu.svelte";
  import RadioChip from "./RadioChip.svelte";
  import SuggestionChip from "../library/SuggestionChip.svelte";
  import { reasonText } from "../../lib/reasons";

  // `onclose` turns the panel into the floating queue opened from the player.
  let { onclose }: { onclose?: () => void } = $props();

  // The whole queue is reachable, but rendered in chunks: everything up to the
  // current song plus CHUNK more; the next chunk is appended when the end
  // sentinel comes near the bottom of the scroll area.
  const CHUNK = 100;
  let shown = $state(CHUNK);
  let bodyEl = $state<HTMLElement>();
  let sentinel = $state<HTMLElement>();
  const items = $derived(
    player.queue.slice(0, player.index + 1 + shown).map((track, index) => ({ track, index, key: player.keys[index] })),
  );
  const upcoming = $derived(player.queue.length - player.index - 1);

  // The page the queue came from, if the context names one that has a route.
  const source = $derived.by(() => {
    const [kind, id] = player.context.split(":");
    if (!/^\d+$/.test(id ?? "")) return undefined;
    switch (kind) {
      case "album":
        return { href: `/albums/${id}`, label: m.queue_source_album() };
      case "artist":
        return { href: `/artists/${id}`, label: m.queue_source_artist() };
      case "playlist":
        return { href: `/playlists/${id}`, label: m.queue_source_playlist() };
      case "mix":
        return { href: `/mixes/${id}`, label: m.queue_source_mix() };
      case "theme":
        return { href: `/themes/${id}`, label: m.queue_source_theme() };
      default:
        return undefined;
    }
  });

  // When the floating queue opens, the current song is centred in it. Only
  // there: in the side panel this must not move anything.
  let centered = false;
  $effect(() => {
    if (!onclose || centered || !bodyEl || !items.length) return;
    const row = bodyEl.querySelector<HTMLElement>("li.current");
    if (!row) return;
    centered = true;
    const b = bodyEl.getBoundingClientRect();
    const r = row.getBoundingClientRect();
    bodyEl.scrollTop += r.top - b.top - (b.height - r.height) / 2;
  });

  // Mobile sheet: dragging the grab bar or header down closes it.
  let sheetDy = $state(0);
  let sheetDragging = $state(false);
  function sheetDown(e: PointerEvent) {
    if (!onclose || e.button !== 0 || (e.target as HTMLElement).closest("button, a")) return;
    const el = e.currentTarget as HTMLElement;
    el.setPointerCapture(e.pointerId);
    const startY = e.clientY;
    sheetDragging = true;
    const move = (ev: PointerEvent) => (sheetDy = Math.max(ev.clientY - startY, 0));
    const up = (ev: PointerEvent) => {
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerup", up);
      el.removeEventListener("pointercancel", up);
      const dy = ev.clientY - startY;
      sheetDragging = false;
      sheetDy = 0;
      if (ev.type === "pointerup" && dy > 60) onclose?.();
    };
    el.addEventListener("pointermove", move);
    el.addEventListener("pointerup", up);
    el.addEventListener("pointercancel", up);
  }

  const hasMore = $derived(player.queue.length > player.index + 1 + shown);
  $effect(() => {
    // Reading `shown` re-creates the observer, so a still-visible sentinel loads the next chunk too.
    shown;
    if (!sentinel || !bodyEl) return;
    const io = new IntersectionObserver((e) => e.some((x) => x.isIntersecting) && (shown += CHUNK), {
      root: bodyEl,
      rootMargin: "600px 0px",
    });
    io.observe(sentinel);
    return () => io.disconnect();
  });
  // While casting, a 24 px strip sits above the player bar; the sheet stays clear of it.
  const strip = $derived(player.casting || player.airplayActive);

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

{#if onclose}
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div class="backdrop" style:--strip={strip ? "24px" : "0px"} onclick={onclose}></div>
{/if}
<aside
  class="card upnext"
  class:floating={!!onclose}
  class:dragging-sheet={sheetDragging}
  aria-label={m.queue()}
  style:transform={sheetDy ? `translateY(${sheetDy}px)` : undefined}
  style:--strip={strip ? "24px" : "0px"}
>
  <div class="top" onpointerdown={sheetDown} role="presentation">
    {#if onclose}<span class="grab" aria-hidden="true"></span>{/if}
    <div class="head">
      <h2>{m.queue()}</h2>
      <div class="head-actions">
        {#if source}
          <a class="link source" href={source.href} onclick={onclose}>{source.label}</a>
        {/if}
        {#if upcoming > 0}
          <button type="button" class="link" onclick={() => player.clearUpcoming()}>{m.queue_clear()}</button>
        {/if}
        <button
          type="button"
          class="icon-btn on-tint shuffle"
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
          <button type="button" class="icon-btn on-tint" aria-label={m.close()} onclick={onclose}><Icon name="close" /></button>
        {/if}
      </div>
    </div>
  </div>
  <div class="body" bind:this={bodyEl}>
    <RadioChip />
    {#if player.queue.length === 0}
      <p class="muted">{m.up_next_empty()}</p>
    {:else}
      <ol class:dragging={!!drag}>
        {#each items as { track: t, index, key } (key)}
          {@const isNow = index === player.index}
          {@const isNext = index > player.index}
          {@const sug = isNext ? player.suggestionAt(index) : undefined}
          {@const why = isNext ? reasonText(sug ?? player.reasonAt(index)) : undefined}
          <li
            class:current={isNow}
            class:played={index < player.index}
            class:lifted={drag?.from === index}
            class:suggestion={!!sug}
            style:transform={shift(index)}
          >
            {#if isNext}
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
            {:else}
              <span class="spacer" aria-hidden="true"></span>
            {/if}
            <button type="button" class="song" aria-current={isNow ? "true" : undefined} onclick={() => player.playAt(index)}>
              <Cover albumId={t.album.id} hasCover={t.hasCover} rev={t.coverRev} size="44px" radius="10px" />
              <span class="meta">
                <span class="head">
                  <span class="title">{t.title}</span>
                  {#if sug}<SuggestionChip />{/if}
                </span>
                <span class="muted small">{t.artist.name}</span>
                {#if why}<span class="why">{why}</span>{/if}
              </span>
              {#if isNow}<span class="bars" class:paused={!player.playing} aria-hidden="true"><i></i><i></i><i></i></span>{/if}
              <span class="muted small num">{duration(t.durationMs)}</span>
            </button>
            {#if isNow}
              <TrackMenu tracks={[t]} label={t.title} />
            {:else if isNext}
              <button type="button" class="remove" aria-label={m.queue_remove({ title: t.title })} onclick={() => player.remove(index)}>
                <Icon name="close" size={16} />
              </button>
            {:else}
              <span class="spacer wide" aria-hidden="true"></span>
            {/if}
          </li>
        {/each}
      </ol>
      {#if hasMore}<div class="sentinel" bind:this={sentinel} aria-hidden="true"></div>{/if}
    {/if}
  </div>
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
    max-height: calc(100dvh - var(--fj-header-h) - var(--fj-player-h) - 56px);
    overflow: hidden;
  }
  .top {
    flex-shrink: 0;
  }
  .body {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding-right: 6px;
  }
  .sentinel {
    height: 1px;
    flex-shrink: 0;
  }
  .grab,
  .backdrop {
    display: none;
  }
  .source {
    text-decoration: none;
    display: inline-flex;
    align-items: center;
    background: var(--fj-tint);
    color: var(--fj-text);
  }
  .spacer {
    width: 32px;
    flex-shrink: 0;
  }
  .spacer.wide {
    width: 40px;
  }
  li.played .title,
  li.played .muted,
  li.played :global(.cover) {
    opacity: 0.6;
  }
  li.current {
    background: var(--fj-tint);
  }
  /* Long played parts stay cheap; the current row keeps its menu uncut. */
  li:not(.current, .lifted) {
    content-visibility: auto;
    contain-intrinsic-size: auto 58px;
  }
  .bars {
    display: inline-flex;
    align-items: flex-end;
    gap: 2px;
    height: 14px;
    flex-shrink: 0;
  }
  .bars i {
    width: 3px;
    height: 100%;
    border-radius: 1.5px;
    background: var(--fj-text);
    transform-origin: bottom;
    animation: bar 0.9s ease-in-out infinite;
  }
  .bars i:nth-child(2) {
    animation-delay: -0.3s;
  }
  .bars i:nth-child(3) {
    animation-delay: -0.6s;
  }
  .bars.paused i {
    animation-play-state: paused;
    transform: scaleY(0.4);
  }
  @keyframes bar {
    0%,
    100% {
      transform: scaleY(0.3);
    }
    50% {
      transform: scaleY(1);
    }
  }
  .floating {
    position: fixed;
    top: auto;
    right: 16px;
    bottom: calc(var(--fj-player-h) + 12px);
    width: min(420px, calc(100vw - 32px));
    max-height: min(640px, calc(100dvh - var(--fj-player-h) - var(--fj-header-h) - 24px));
    z-index: 40;
    box-shadow: 0 24px 60px -20px rgb(0 0 0 / 0.4);
  }
  @media (max-width: 900px) {
    .backdrop {
      display: block;
      position: fixed;
      inset: 0 0 calc(var(--fj-player-h) + var(--strip, 0px)) 0;
      z-index: 39;
      background: rgb(0 0 0 / 0.4);
    }
    .floating {
      left: 0;
      right: 0;
      bottom: calc(var(--fj-player-h) + var(--strip, 0px));
      width: auto;
      /* dvh, not vh: vh ignores the phone browser's own bars, which cut off the top. */
      max-height: min(75dvh, calc(100dvh - var(--fj-player-h) - var(--strip, 0px) - 12px));
      border-radius: 24px 24px 0 0;
      box-shadow: none;
      padding: 8px 10px 12px 16px;
      animation: sheet-up 0.22s ease-out;
    }
    .floating.dragging-sheet {
      transition: none;
    }
    .floating .top {
      touch-action: none;
      cursor: grab;
    }
    .grab {
      display: block;
      width: 40px;
      height: 5px;
      border-radius: 3px;
      margin: 4px auto 0;
      background: color-mix(in srgb, var(--fj-muted) 45%, transparent);
    }
  }
  @keyframes sheet-up {
    from {
      transform: translateY(40%);
      opacity: 0;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .floating {
      animation: none;
    }
    .bars i {
      animation: none;
      transform: scaleY(0.6);
    }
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
  @media (hover: hover) {
    .song:hover {
      background: var(--fj-tint);
    }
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
  /* The head keeps to one line on narrow phones. */
  @media (max-width: 480px) {
    .head-actions {
      gap: 2px;
    }
    .head-actions .link {
      white-space: nowrap;
      padding: 6px 5px;
    }
    .head-actions .icon-btn {
      width: 38px;
      height: 38px;
    }
    .head-actions .shuffle {
      margin-right: 4px;
    }
    .top h2 {
      font-size: 16px;
    }
  }
</style>
