<script lang="ts">
  // The upcoming songs. Songs can be reordered by dragging the handle (mouse
  // or touch) or with the arrow keys on it, and removed one by one.
  import { m } from "../lib/paraglide/messages.js";
  import { player } from "../lib/player.svelte";
  import { duration } from "../lib/format";
  import { toast } from "../lib/toast.svelte";
  import Cover from "./Cover.svelte";
  import Icon from "./Icon.svelte";
  import TrackMenu from "./TrackMenu.svelte";
  import RadioChip from "./RadioChip.svelte";
  import SuggestionChip from "./SuggestionChip.svelte";
  import { reasonText } from "../lib/reasons";
  import { tick } from "svelte";

  // `onclose` turns the panel into the floating queue opened from the player.
  let { onclose }: { onclose?: () => void } = $props();

  // The whole upcoming list is reachable, but rendered in chunks: the next one is
  // appended when the end sentinel comes near the bottom of the scroll area.
  const CHUNK = 100;
  let shown = $state(CHUNK);
  let bodyEl = $state<HTMLElement>();
  let sentinel = $state<HTMLElement>();
  const items = $derived(
    player.upNext.slice(0, shown).map((track, i) => ({ track, index: player.index + 1 + i, key: player.keys[player.index + 1 + i] })),
  );
  const played = $derived(player.queue.slice(0, player.index).map((track, index) => ({ track, index, key: player.keys[index] })));
  const now = $derived(player.current);
  let showPlayed = $state(false);
  let currentEl = $state<HTMLElement>();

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

  // The current song stays in view: when the queue opens and when played songs unfold.
  // Only in the floating queue: in the side panel this would scroll the page.
  $effect(() => {
    if (onclose) currentEl?.scrollIntoView({ block: "nearest" });
  });
  async function togglePlayed() {
    showPlayed = !showPlayed;
    await tick();
    currentEl?.scrollIntoView({ block: "nearest" });
  }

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

  const hasMore = $derived(player.upNext.length > shown);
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
        {#if onclose}
          <button type="button" class="icon-btn on-tint" aria-label={m.close()} onclick={onclose}><Icon name="close" /></button>
        {/if}
      </div>
    </div>
  </div>
  <div class="body" bind:this={bodyEl}>
    {#if played.length}
      <button type="button" class="played-toggle" aria-expanded={showPlayed} onclick={togglePlayed}>
        <span class="chev" class:open={showPlayed}><Icon name="chevron" size={16} /></span>
        {m.queue_played({ count: String(played.length) })}
      </button>
      {#if showPlayed}
        <ol class="played">
          {#each played as { track: t, index, key } (key)}
            <li>
              <button type="button" class="song" onclick={() => player.playAt(index)}>
                <Cover albumId={t.album.id} hasCover={t.hasCover} rev={t.coverRev} size="44px" radius="10px" />
                <span class="meta">
                  <span class="title">{t.title}</span>
                  <span class="muted small">{t.artist.name}</span>
                </span>
                <span class="muted small num">{duration(t.durationMs)}</span>
              </button>
            </li>
          {/each}
        </ol>
      {/if}
    {/if}
    {#if now}
      <div class="current" bind:this={currentEl}>
        <Cover albumId={now.album.id} hasCover={now.hasCover} rev={now.coverRev} size="44px" radius="10px" />
        <span class="meta">
          <span class="muted small label">{m.queue_now_playing()}</span>
          <span class="title">{now.title}</span>
          <span class="muted small">{now.artist.name}</span>
        </span>
        <span class="muted small num">{duration(now.durationMs)}</span>
        <TrackMenu tracks={[now]} label={now.title} />
      </div>
    {/if}
    <div class="sub">
      <h3>{m.up_next()}</h3>
      {#if items.length}
        <button type="button" class="link" onclick={() => player.clearUpcoming()}>{m.queue_clear()}</button>
      {:else if !player.radio}
        <span class="muted small">{m.radio_off()}</span>
      {/if}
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
    max-height: calc(100vh - var(--fj-header-h) - var(--fj-player-h) - 56px);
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
  h3 {
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
    text-transform: none;
    margin: 0;
  }
  .sub {
    display: flex;
    justify-content: space-between;
    align-items: center;
    min-height: 44px;
  }
  .source {
    text-decoration: none;
    display: inline-flex;
    align-items: center;
    background: var(--fj-tint);
    color: var(--fj-text);
  }
  .played-toggle {
    display: flex;
    align-items: center;
    gap: 6px;
    min-height: 44px;
    padding: 0 12px 0 8px;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-muted);
    font-size: 14px;
    font-weight: 600;
    align-self: flex-start;
  }
  .played-toggle:hover {
    color: var(--fj-text);
    background: var(--fj-tint);
  }
  .chev {
    display: flex;
    transform: rotate(-90deg);
    transition: transform 0.15s ease;
  }
  .chev.open {
    transform: none;
  }
  .played .title,
  .played .song :global(img) {
    opacity: 0.75;
  }
  .current {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 64px;
    padding: 6px 6px 6px 8px;
    border-radius: 14px;
    background: var(--fj-tint);
  }
  .label {
    font-weight: 600;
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
      max-height: 75vh;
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
    .chev {
      transition: none;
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
