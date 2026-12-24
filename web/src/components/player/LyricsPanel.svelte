<script lang="ts">
  // Lyrics of the current song on a full-width colour block. Synced lyrics
  // highlight the current line and scroll along; tapping a line jumps there.
  // Scrolling by hand pauses the follow mode until "Follow along" is tapped.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type Lyrics } from "../../lib/api";
  import { player } from "../../lib/player.svelte";
  import { downloads } from "../../lib/downloads.svelte";
  import Icon from "../ui/Icon.svelte";

  let { onclose }: { onclose: () => void } = $props();

  // Small cache so skipping back and forth doesn't refetch.
  const cache = new Map<number, Lyrics>();
  let lyrics = $state<Lyrics | null>(null);
  let failed = $state(false);
  let follow = $state(true);
  let box = $state<HTMLDivElement>();

  const track = $derived(player.current);

  $effect(() => {
    const id = track?.id;
    lyrics = null;
    failed = false;
    follow = true;
    if (id === undefined) return;
    const hit = cache.get(id);
    if (hit) {
      lyrics = hit;
      return;
    }
    let stale = false;
    api
      .lyrics(id)
      .then((l) => {
        cache.set(id, l);
        if (!stale) lyrics = l;
      })
      .catch(() => !stale && (failed = true));
    return () => (stale = true);
  });

  // Index of the line being sung: the last one that has started.
  const active = $derived.by(() => {
    const lines = lyrics?.lines;
    if (!lines) return -1;
    const t = player.currentTime * 1000 + 150; // show a line just before it starts
    let lo = 0;
    let hi = lines.length - 1;
    let found = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (lines[mid].start <= t) {
        found = mid;
        lo = mid + 1;
      } else hi = mid - 1;
    }
    return found;
  });

  let programmatic = false;
  $effect(() => {
    if (!follow || active < 0 || !box) return;
    const el = box.querySelector<HTMLElement>(`[data-line="${active}"]`);
    if (!el) return;
    programmatic = true;
    box.scrollTo({ top: el.offsetTop - box.clientHeight * 0.35, behavior: "smooth" });
    setTimeout(() => (programmatic = false), 600);
  });

  function userScrolled() {
    if (!programmatic && lyrics?.lines) follow = false;
  }

  const sourceName = $derived(
    lyrics?.source === "file"
      ? m.lyrics_source_file()
      : lyrics?.source === "tags"
        ? m.lyrics_source_tags()
        : lyrics?.source === "lrclib"
          ? m.lyrics_source_lrclib()
          : "",
  );
</script>

<section class="lyrics" aria-label={m.lyrics()}>
  <div class="top">
    <div class="what">
      {#if track}
        <strong>{track.title}</strong>
        <span>{track.artist.name}</span>
      {/if}
    </div>
    <button type="button" class="round" aria-label={m.close()} onclick={onclose}><Icon name="close" /></button>
  </div>

  <!-- svelte-ignore a11y_no_static_element_interactions (wheel/touch only pause auto-scroll) -->
  <div class="scroll" bind:this={box} onwheel={userScrolled} ontouchmove={userScrolled}>
    <div class="inner">
      {#if !track}
        <p class="note">{m.lyrics_nothing_playing()}</p>
      {:else if failed}
        <p class="note">{downloads.offline ? m.off_needs_server() : m.load_error()}</p>
      {:else if !lyrics}
        <p class="note">{m.lyrics_loading()}</p>
      {:else if lyrics.lines}
        {#each lyrics.lines as line, i (i)}
          <button
            type="button"
            class="line"
            class:past={i < active}
            class:now={i === active}
            data-line={i}
            onclick={() => {
              player.seek(line.start / 1000);
              follow = true;
            }}
          >
            {line.text || "♪"}
          </button>
        {/each}
      {:else if lyrics.text}
        <p class="plain">{lyrics.text}</p>
      {:else if lyrics.instrumental}
        <p class="note big">{m.lyrics_instrumental()}</p>
      {:else}
        <p class="note">{m.lyrics_none()}</p>
      {/if}
      {#if sourceName}<p class="source">{m.lyrics_source({ source: sourceName })}</p>{/if}
    </div>
  </div>

  {#if !follow}
    <button type="button" class="follow" onclick={() => (follow = true)}>{m.lyrics_follow()}</button>
  {/if}
</section>

<style>
  .lyrics {
    position: fixed;
    left: 0;
    right: 0;
    top: var(--fj-header-h);
    bottom: var(--fj-player-h);
    z-index: 30;
    background: var(--fj-block);
    color: var(--fj-on-block);
    display: flex;
    flex-direction: column;
    animation: in 0.2s ease-out;
  }
  @keyframes in {
    from {
      opacity: 0;
      transform: translateY(12px);
    }
  }
  .top {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 16px;
    padding: 20px var(--fj-gutter) 0;
  }
  .what {
    display: flex;
    flex-direction: column;
    min-width: 0;
    font-size: 15px;
  }
  .what strong,
  .what span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .what span {
    opacity: 0.7;
  }
  .round {
    width: 44px;
    height: 44px;
    flex-shrink: 0;
    border: 0;
    border-radius: 22px;
    background: color-mix(in srgb, var(--fj-on-block) 12%, transparent);
    color: inherit;
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .scroll {
    flex: 1;
    overflow-y: auto;
    scrollbar-width: none;
  }
  .inner {
    max-width: 820px;
    margin: 0 auto;
    padding: 6vh var(--fj-gutter) 40vh;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
  }
  .line {
    border: 0;
    background: transparent;
    color: inherit;
    text-align: left;
    font: inherit;
    font-size: clamp(24px, 3.2vw, 38px);
    font-weight: 700;
    letter-spacing: -0.02em;
    line-height: 1.2;
    padding: 8px 0;
    opacity: 0.45;
    transition: opacity 0.25s;
    cursor: pointer;
  }
  .line.past {
    opacity: 0.3;
  }
  .line.now {
    opacity: 1;
  }
  .line:hover {
    opacity: 0.8;
  }
  .plain {
    white-space: pre-line;
    font-size: clamp(20px, 2.4vw, 28px);
    font-weight: 600;
    line-height: 1.45;
    margin: 0;
  }
  .note {
    font-size: 20px;
    font-weight: 600;
    opacity: 0.8;
    margin: 0;
  }
  .note.big {
    font-size: clamp(28px, 4vw, 44px);
  }
  .source {
    margin: 40px 0 0;
    font-size: 13px;
    opacity: 0.6;
  }
  .follow {
    position: absolute;
    left: 50%;
    bottom: 20px;
    transform: translateX(-50%);
    border: 0;
    height: 44px;
    padding: 0 20px;
    border-radius: 22px;
    background: var(--fj-on-block);
    color: var(--fj-block);
    font-size: 15px;
    font-weight: 700;
  }
  @media (prefers-reduced-motion: reduce) {
    .lyrics {
      animation: none;
    }
  }
</style>
