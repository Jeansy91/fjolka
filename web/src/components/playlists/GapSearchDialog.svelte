<script lang="ts">
  // Manual search at a gap of an imported playlist: correct what the song of the source list is. The person
  // searches freely, then picks a song of the library, or a MusicBrainz recording together with one of the albums
  // it appears on. Admins can also search the indexers for the current album.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type GapCandidates, type GapGroup, type GapRecording, type ImportGap } from "../../lib/api";
  import { duration } from "../../lib/format";
  import { requests } from "../../lib/requests.svelte";
  import { session } from "../../lib/session.svelte";
  import { toast } from "../../lib/toast.svelte";
  import Cover from "../library/Cover.svelte";
  import Icon from "../ui/Icon.svelte";
  import Modal from "../ui/Modal.svelte";
  import ReleaseSearchDialog from "../requests/ReleaseSearchDialog.svelte";
  import StatusChip from "../ui/StatusChip.svelte";

  let { importId, gap, onclose, onchosen }: { importId: number; gap: ImportGap; onclose: () => void; onchosen: () => void } = $props();

  let query = $state("");
  let result = $state<GapCandidates | null>(null);
  let loading = $state(true);
  let errorCode = $state("");
  let choosing = $state(false);
  let indexers = $state(false);
  let preparing = $state(false);
  let input: HTMLInputElement | undefined = $state();
  let ctrl: AbortController | null = null;

  const source = $derived([gap.artists.join(", "), gap.title].filter(Boolean).join(" – "));
  const subtitle = $derived(m.gsearch_source({ song: gap.album ? `${source} (${gap.album})` : source }));
  const current = $derived(result?.current ?? null);
  const canWish = $derived(!!current && current.status === "none");
  const canIndexers = $derived(session.isAdmin && (requests.info?.downloadsConfigured ?? false) && !!current && current.status !== "library");

  async function search(q: string) {
    ctrl?.abort();
    const mine = (ctrl = new AbortController());
    loading = true;
    errorCode = "";
    try {
      const r = await api.gapCandidates(importId, gap.position, q.trim(), mine.signal);
      if (mine.signal.aborted) return;
      result = r;
      query = r.query;
    } catch (e) {
      if ((e as Error).name === "AbortError") return;
      errorCode = e instanceof ApiError ? (e.code ?? "failed") : "failed";
    } finally {
      if (ctrl === mine) loading = false;
    }
  }

  onMount(() => {
    if (!requests.info) requests.loadInfo();
    search("");
    return () => ctrl?.abort();
  });

  const errorText = $derived(
    errorCode === "musicbrainz_busy" ? m.gsearch_busy() : errorCode === "offline" ? m.gsearch_offline() : m.gsearch_failed(),
  );

  function submit(e: Event) {
    e.preventDefault();
    if (query.trim()) search(query);
  }

  async function choose(choice: Parameters<typeof api.chooseGap>[2], done: string) {
    if (choosing) return;
    choosing = true;
    try {
      await api.chooseGap(importId, gap.position, choice);
      toast.show(done);
      onchosen();
    } catch (e) {
      const code = e instanceof ApiError ? e.code : "";
      toast.show(code === "not_editable" ? m.gsearch_err_not_editable() : code === "release_group_mismatch" ? m.gsearch_err_mismatch() : m.error_generic());
    } finally {
      choosing = false;
    }
  }

  const takeSong = (songId: number) => choose({ songId }, m.gsearch_done_song({ title: gap.title }));
  const takeAlbum = (r: GapRecording, g: GapGroup) =>
    choose({ recordingMbid: r.mbid, releaseGroupMbid: g.mbid }, m.gsearch_done_album({ title: gap.title, album: g.title }));

  /** The indexer search needs the album to be wanted: wish for it first (an admin's wish is approved at once). */
  async function openIndexers() {
    if (!current || preparing) return;
    if (current.status === "none") {
      preparing = true;
      const req = await requests.submit("album", current.mbid, current.title);
      preparing = false;
      if (!req) return;
    }
    indexers = true;
  }

  /** Wish for the current album (same as in the playlist), then let the row update. */
  async function wishCurrent() {
    if (!current || preparing) return;
    preparing = true;
    try {
      const req = await requests.submit("album", current.mbid, current.title);
      if (req) onchosen();
    } finally {
      preparing = false;
    }
  }

  function grabbed() {
    indexers = false;
    onchosen();
  }

  function statusChip(g: GapGroup): { tone: "ok" | "info" | "wait"; label: string } | null {
    switch (g.status) {
      case "library":
        return { tone: "ok", label: m.gsearch_in_library() };
      case "wanted":
        return { tone: "info", label: m.gsearch_wanted() };
      case "requested":
        return { tone: "wait", label: m.gsearch_requested() };
    }
    return null;
  }
  const albumMeta = (g: GapGroup) => [g.artist, [g.primaryType, ...g.secondaryTypes].filter(Boolean).join(" · "), g.year].filter(Boolean).join(" · ");
</script>

<Modal title={m.gsearch_title()} {subtitle} width={760} {onclose}>
  <div class="content">
    <section class="current" aria-labelledby="gs-current">
      <h3 id="gs-current">{m.gsearch_current()}</h3>
      <div class="cur">
        <div class="cur-text">
          {#if current}
            <span class="name">{current.title}</span>
            <span class="muted small">{[current.artist, current.type, current.year].filter(Boolean).join(" · ")}</span>
          {:else if loading && !result}
            <span class="muted">…</span>
          {:else}
            <span class="muted">{m.gsearch_current_none()}</span>
          {/if}
        </div>
        {#if current && (canWish || canIndexers)}
          <div class="cur-actions">
            {#if canWish}
              <button type="button" class="pick" disabled={preparing} aria-label={m.pimport_wish_aria({ album: current.title })} onclick={wishCurrent}>
                <Icon name="plus" size={16} />{m.pimport_wish()}
              </button>
            {/if}
            {#if canIndexers}
              <button type="button" class="pick" disabled={preparing} aria-label={m.gsearch_indexers_aria({ album: current.title })} onclick={openIndexers}>
                <Icon name="search" size={16} />{m.gsearch_indexers()}
              </button>
            {/if}
          </div>
        {/if}
      </div>
    </section>

    <form class="searchbar" role="search" onsubmit={submit}>
      <input bind:this={input} bind:value={query} type="search" class="field" aria-label={m.gsearch_field()} placeholder={m.gsearch_field()} autocomplete="off" enterkeyhint="search" />
      <button type="submit" class="pick strong" disabled={loading || !query.trim()}>{m.gsearch_go()}</button>
    </form>

    {#if loading}
      <div class="loading" role="status" aria-live="polite">
        <span class="spinner" aria-hidden="true"></span>
        <p class="muted">{m.gsearch_loading()}</p>
      </div>
    {:else if errorCode}
      <p class="note" role="alert">{errorText}</p>
      {#if errorCode !== "offline"}
        <div><button type="button" class="pick strong" onclick={() => search(query)}>{m.retry()}</button></div>
      {/if}
    {:else if result}
      <section aria-labelledby="gs-lib">
        <h3 id="gs-lib">{m.gsearch_library()}</h3>
        {#if result.library.length}
          <ul class="list">
            {#each result.library as s (s.songId)}
              <li class="item">
                <Cover albumId={s.albumId} hasCover={s.hasCover} rev={s.coverRev} size="44px" radius="10px" />
                <span class="t">
                  <span class="name">{s.title}</span>
                  <span class="muted small clip">{[s.artist, s.album].filter(Boolean).join(" · ")}</span>
                </span>
                {#if s.durationMs > 0}<span class="muted small num">{duration(s.durationMs)}</span>{/if}
                <button type="button" class="pick" disabled={choosing} aria-label={m.gsearch_take_aria({ title: s.title, artist: s.artist })} onclick={() => takeSong(s.songId)}>
                  {m.gsearch_take()}
                </button>
              </li>
            {/each}
          </ul>
        {:else}
          <p class="note">{m.gsearch_library_empty()}</p>
        {/if}
      </section>

      <section aria-labelledby="gs-mb">
        <h3 id="gs-mb">{m.gsearch_mb()}</h3>
        {#if result.musicbrainz.length}
          <ul class="recs">
            {#each result.musicbrainz as r (r.mbid)}
              <li class="rec">
                <div class="rhead">
                  <span class="name">{r.title}</span>
                  <span class="muted small">{[r.artist, r.lengthMs > 0 ? duration(r.lengthMs) : ""].filter(Boolean).join(" · ")}</span>
                </div>
                {#if r.groups.length}
                  <ul class="albums">
                    {#each r.groups as g (g.mbid)}
                      {@const chip = statusChip(g)}
                      <li class="album" class:cur-album={g.current}>
                        <span class="t">
                          <span class="aname clip">{g.title}</span>
                          <span class="muted small clip">{albumMeta(g)}</span>
                        </span>
                        <span class="chips">
                          {#if g.explicit}<StatusChip tone="neutral" label={m.gsearch_explicit()} />{/if}
                          {#if g.clean}<StatusChip tone="neutral" label={m.gsearch_clean()} />{/if}
                          {#if chip}<StatusChip tone={chip.tone} label={chip.label} />{/if}
                          {#if g.current}<StatusChip tone="info" label={m.gsearch_current_chip()} />{/if}
                        </span>
                        <button type="button" class="pick" disabled={choosing} aria-label={m.gsearch_album_aria({ album: g.title, title: gap.title })} onclick={() => takeAlbum(r, g)}>
                          {m.gsearch_album()}
                        </button>
                      </li>
                    {/each}
                  </ul>
                {:else}
                  <p class="muted small nogroups">{m.gsearch_no_albums()}</p>
                {/if}
              </li>
            {/each}
          </ul>
        {:else}
          <p class="note">{m.gsearch_mb_empty()}</p>
        {/if}
      </section>
    {/if}
  </div>
</Modal>

{#if indexers && current}
  <ReleaseSearchDialog mbid={current.mbid} title={current.title} artist={current.artist} profileId={null} onclose={() => (indexers = false)} ongrabbed={grabbed} />
{/if}

<style>
  .content {
    display: flex;
    flex-direction: column;
    gap: 20px;
    padding-bottom: 8px;
  }
  h3 {
    font-size: 16px;
    margin: 0 0 8px;
  }
  .small {
    font-size: 13px;
  }
  .clip {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .name,
  .aname {
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .cur {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 12px 16px;
    border-radius: 16px;
    background: var(--fj-tint);
  }
  .cur-text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .searchbar {
    display: flex;
    gap: 8px;
  }
  .field {
    flex: 1;
    min-width: 0;
    height: 44px;
    padding: 0 18px;
    border: 0;
    border-radius: 22px;
    background: var(--fj-bg);
    color: var(--fj-text);
    font: inherit;
    font-size: 15px;
  }
  .pick {
    height: 44px;
    padding: 0 18px;
    border: 0;
    border-radius: 22px;
    background: var(--fj-tint);
    color: var(--fj-text);
    font-size: 14px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    white-space: nowrap;
    flex-shrink: 0;
  }
  .pick:hover:not(:disabled) {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .pick.strong {
    background: var(--fj-text);
    color: var(--fj-bg);
  }
  .pick:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .note {
    background: var(--fj-tint);
    padding: 12px 16px;
    border-radius: 14px;
    font-size: 14px;
    margin: 0;
  }
  .loading {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 24px 0;
  }
  .spinner {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    border: 3px solid var(--fj-track);
    border-top-color: var(--fj-text);
    animation: spin 0.9s linear infinite;
    flex-shrink: 0;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .list,
  .recs,
  .albums {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .item {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 6px 8px 6px 6px;
    border-radius: 16px;
    background: var(--fj-bg);
  }
  .t {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .rec {
    border-radius: 18px;
    background: var(--fj-bg);
    padding: 12px 8px 8px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .rhead {
    display: flex;
    flex-direction: column;
    padding: 0 8px;
  }
  .nogroups {
    margin: 0;
    padding: 0 8px 4px;
  }
  .album {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 6px 6px 12px;
    border-radius: 14px;
    background: var(--fj-surface);
  }
  .album.cur-album {
    background: var(--fj-tint);
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 4px;
  }
  .cur-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    flex-shrink: 0;
  }
  @media (max-width: 720px) {
    .album {
      flex-wrap: wrap;
    }
    .album .t {
      flex-basis: 100%;
    }
    .chips {
      flex: 1;
      justify-content: flex-start;
    }
  }
  @media (max-width: 560px) {
    .cur {
      flex-direction: column;
      align-items: stretch;
      gap: 10px;
    }
    .cur-actions {
      flex-shrink: 1;
    }
    .album {
      gap: 8px;
      padding: 8px 8px 8px 12px;
    }
    .chips {
      flex: 1 1 0;
      min-width: 0;
    }
    .chips:empty {
      display: none;
    }
    .album > .pick {
      margin-left: auto;
    }
  }
</style>
