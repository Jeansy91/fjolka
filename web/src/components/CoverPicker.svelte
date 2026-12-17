<script lang="ts">
  // Admin dialog to choose an album's cover: the cover from the music folder
  // and online candidates (clean editions first), or "Automatic".
  import { onMount } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, type CoverCandidate, type CoverCandidates } from "../lib/api";
  import { covers } from "../lib/covers.svelte";
  import { toast } from "../lib/toast.svelte";
  import Icon from "./Icon.svelte";

  let {
    albumId,
    title,
    hasRelease,
    onclose,
    onchanged,
  }: {
    albumId: number;
    title: string;
    /** Whether the album has a MusicBrainz release group (otherwise only the local cover exists). */
    hasRelease: boolean;
    onclose: () => void;
    onchanged: (change: { coverRev: number; hasCover: boolean }) => void;
  } = $props();

  let dialog: HTMLDialogElement;
  let data = $state<CoverCandidates | null>(null);
  let failed = $state(false);
  let busy = $state(false);

  onMount(() => {
    dialog.showModal();
    const ctrl = new AbortController();
    api
      .coverCandidates(albumId, ctrl.signal)
      .then((d) => (data = d))
      .catch((e) => {
        if (e.name !== "AbortError") failed = true;
      });
    return () => ctrl.abort();
  });

  const sourceName = (c: CoverCandidate) =>
    c.source === "local" ? m.cover_source_local() : c.source === "caa" ? m.cover_source_caa() : m.cover_source_fanart();

  function caption(c: CoverCandidate): string {
    const place = [c.country, c.date?.slice(0, 4)].filter(Boolean).join(" ");
    return [sourceName(c), place].filter(Boolean).join(" · ");
  }

  async function choose(pick: { candidate: string } | { source: "local" | "auto" }) {
    if (busy) return;
    busy = true;
    try {
      const change = await api.setCover(albumId, pick);
      covers.set(albumId, change.coverRev);
      onchanged(change);
      toast.show(m.cover_saved());
      dialog.close();
    } catch {
      toast.show(m.cover_save_failed());
      busy = false;
    }
  }

  const online = $derived(data?.candidates.filter((c) => c.source !== "local") ?? []);
  const note = $derived(
    !data ? "" : !data.online ? m.cover_offline() : !hasRelease ? m.cover_no_group() : online.length === 0 ? m.cover_none_online() : "",
  );

  // Close when the backdrop is clicked.
  function backdrop(e: MouseEvent) {
    if (e.target === dialog) dialog.close();
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions (Escape closes a modal dialog natively) -->
<dialog bind:this={dialog} class="picker card" aria-labelledby="cover-picker-title" onclose={onclose} onclick={backdrop}>
  <header>
    <div>
      <h2 id="cover-picker-title">{m.cover_picker_title()}</h2>
      <p class="muted album">{title}</p>
    </div>
    <button type="button" class="close" aria-label={m.cover_close()} onclick={() => dialog.close()}><Icon name="close" /></button>
  </header>

  <div class="body">
    <p class="muted hint">{m.cover_picker_hint()}</p>

    <button type="button" class="auto" class:on={data?.mode === "auto"} aria-pressed={data?.mode === "auto"} disabled={busy || !data} onclick={() => choose({ source: "auto" })}>
      <strong>{m.cover_auto()}</strong>
      <span class="muted">{m.cover_auto_hint()}</span>
    </button>

    {#if failed}
      <p class="note" role="alert">{m.cover_error()}</p>
    {:else if !data}
      <p class="muted" role="status">{m.cover_loading()}</p>
    {:else}
      {#if note}<p class="muted" role="status">{note}</p>{/if}
      <ul class="grid">
        {#each data.candidates as c (c.id)}
          {@const text = caption(c)}
          <li>
            <button
              type="button"
              class="pick"
              class:current={c.current}
              aria-pressed={c.current}
              aria-label={m.cover_pick({ caption: text })}
              disabled={busy}
              onclick={() => choose(c.source === "local" ? { source: "local" } : { candidate: c.id })}
            >
              <span class="art">
                <img src={c.previewUrl} alt="" loading="lazy" decoding="async" />
                {#if c.clean === true}<span class="badge clean">{m.cover_badge_clean()}</span>{/if}
                {#if c.clean === false}<span class="badge explicit">{m.cover_badge_explicit()}</span>{/if}
                {#if c.current}<span class="badge now">{m.cover_current()}</span>{/if}
              </span>
              <span class="cap">{text}</span>
              {#if c.disambiguation}<span class="cap muted">{c.disambiguation}</span>{/if}
              {#if c.width && c.height}<span class="cap muted num">{m.cover_size({ width: String(c.width), height: String(c.height) })}</span>{/if}
            </button>
          </li>
        {/each}
      </ul>
    {/if}
  </div>
</dialog>

<style>
  .picker {
    padding: 0;
    border: 0;
    color: var(--fj-text);
    width: min(780px, calc(100vw - 32px));
    max-height: min(86dvh, 900px);
    flex-direction: column;
    overflow: hidden;
  }
  .picker[open] {
    display: flex;
  }
  .picker::backdrop {
    background: rgb(0 0 0 / 0.5);
  }
  header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    padding: 20px 20px 8px 24px;
  }
  h2 {
    font-size: 22px;
  }
  .album {
    margin: 2px 0 0;
    overflow-wrap: anywhere;
  }
  .close {
    flex-shrink: 0;
    width: 44px;
    height: 44px;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .close:hover {
    background: var(--fj-bg);
    color: var(--fj-text);
  }
  .body {
    overflow-y: auto;
    padding: 4px 24px 24px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .hint,
  .body > p {
    margin: 0;
  }
  .note {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .auto {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    min-height: 56px;
    padding: 10px 18px;
    border: 0;
    border-radius: 16px;
    background: transparent;
    box-shadow: 0 0 0 1px var(--fj-line);
    text-align: left;
    color: var(--fj-text);
  }
  .auto.on {
    background: var(--fj-tint);
    box-shadow: 0 0 0 2px var(--fj-text);
  }
  .auto:disabled,
  .pick:disabled {
    opacity: 0.6;
  }
  .grid {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 16px 14px;
  }
  .pick {
    width: 100%;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    padding: 6px;
    border: 0;
    border-radius: 18px;
    background: transparent;
    color: var(--fj-text);
    text-align: left;
  }
  .pick:hover,
  .pick:focus-visible {
    background: var(--fj-bg);
  }
  .pick.current {
    background: var(--fj-tint);
    box-shadow: 0 0 0 2px var(--fj-text);
  }
  .art {
    position: relative;
    width: 100%;
    aspect-ratio: 1 / 1;
    border-radius: var(--fj-radius-cover);
    overflow: hidden;
    background: var(--fj-track);
    margin-bottom: 6px;
  }
  .art img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .badge {
    position: absolute;
    left: 8px;
    padding: 2px 9px;
    border-radius: 11px;
    font-size: 12px;
    font-weight: 700;
    line-height: 18px;
  }
  .badge.clean {
    top: 8px;
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .badge.explicit {
    top: 8px;
    background: var(--fj-surface);
    color: var(--fj-text);
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .badge.now {
    bottom: 8px;
    background: var(--fj-text);
    color: var(--fj-bg);
  }
  .cap {
    font-size: 13px;
    line-height: 1.35;
    overflow-wrap: anywhere;
  }
  @media (max-width: 720px) {
    /* A sheet from the bottom edge. */
    .picker {
      width: 100%;
      max-width: none;
      max-height: 92dvh;
      margin: auto 0 0;
      border-radius: 24px 24px 0 0;
    }
    header {
      padding: 14px 8px 4px 20px;
    }
    .body {
      padding: 4px 16px calc(20px + env(safe-area-inset-bottom));
    }
    .grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 12px 10px;
    }
  }
</style>
