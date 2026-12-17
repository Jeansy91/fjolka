<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, releaseCoverUrl, type AcqSearch, type AcqSongHit } from "../lib/api";
  import { duration } from "../lib/format";
  import { requests } from "../lib/requests.svelte";
  import { session } from "../lib/session.svelte";
  import Cover from "./Cover.svelte";
  import NameTile from "./NameTile.svelte";
  import ReleaseCard from "./ReleaseCard.svelte";
  import StatusChip from "./StatusChip.svelte";
  import "./requests.css";

  // What MusicBrainz knows for the search text and the library doesn't have:
  // artists, albums and songs, each with a way to wish for them. Without
  // acquisition, offline, or when MusicBrainz fails, nothing is shown.
  let {
    q,
    busy = $bindable(false),
    count = $bindable(0),
  }: {
    q: string;
    /** True until it is clear whether there is something to show. */
    busy?: boolean;
    /** Number of hits shown. */
    count?: number;
  } = $props();

  const admin = $derived(session.isAdmin);

  // Whether the server has acquisition and is online is known from the request rules.
  let ready = $state(!!requests.info);
  $effect(() => {
    if (requests.info) {
      ready = true;
      return;
    }
    requests.loadInfo().finally(() => (ready = true));
  });
  const available = $derived(ready && !!requests.info && requests.info.online);
  const online = $derived(requests.info?.online ?? true);

  let result = $state<AcqSearch | null>(null);
  let loading = $state(false);

  $effect(() => {
    const text = q.trim();
    if (!available || !text) {
      result = null;
      loading = false;
      return;
    }
    const ctrl = new AbortController();
    result = null;
    loading = true;
    api
      .acqSearch(text, 8, { songs: true, signal: ctrl.signal })
      .then((r) => {
        result = r;
        loading = false;
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        // Unavailable, offline or disabled: the section just stays away.
        result = null;
        loading = false;
      });
    return () => ctrl.abort();
  });

  // The library's own results show what is already there.
  const artists = $derived((result?.artists ?? []).filter((a) => a.libraryId === null));
  const albums = $derived((result?.albums ?? []).filter((a) => a.status !== "library"));
  const songs = $derived((result?.songs ?? []).filter((s) => s.libraryTrackId === null && s.album?.status !== "library"));
  const total = $derived(artists.length + albums.length + songs.length);

  $effect(() => {
    busy = !ready || loading;
    count = total;
  });

  async function monitorArtist(hit: AcqSearch["artists"][number]) {
    const req = await requests.submit("artist", hit.mbid, hit.name);
    if (!req) return;
    if (req.status === "approved") hit.monitored = true;
    else hit.requested = true;
  }

  let wishing = $state<string | null>(null);
  async function wishAlbum(song: AcqSongHit) {
    const album = song.album;
    if (!album || wishing) return;
    wishing = song.mbid;
    const req = await requests.submit("album", album.mbid, album.title);
    wishing = null;
    if (!req) return;
    const status = req.status === "approved" ? "wanted" : "requested";
    // The same album may be behind more than one song or album hit.
    for (const s of result?.songs ?? []) if (s.album?.mbid === album.mbid) s.album.status = status;
    for (const a of result?.albums ?? []) if (a.mbid === album.mbid) a.status = status;
  }

  const songMeta = (s: AcqSongHit) => [s.artist, s.album?.title, s.album?.year ? String(s.album.year) : ""].filter(Boolean).join(" · ");
</script>

{#if available && (loading || total > 0)}
  <div class="req beyond" aria-busy={loading}>
    <header>
      <h2 class="beyond-title">{m.search_beyond_title()}</h2>
      <p class="muted hint">{m.search_beyond_hint()}</p>
    </header>

    {#if loading}
      <div aria-live="polite">
        <p class="visually-hidden">{m.req_searching()}</p>
        <div class="album-grid skeleton" aria-hidden="true">
          {#each Array(4) as _, i (i)}
            <div class="sk"><span class="sk-cover"></span><span class="sk-line"></span><span class="sk-line short"></span></div>
          {/each}
        </div>
      </div>
    {:else}
      {#if artists.length}
        <section>
          <h3 class="sub-title">{m.search_artists()}</h3>
          <ul class="card rows">
            {#each artists as hit (hit.mbid)}
              <li class="row">
                <NameTile name={hit.name} size="48px" />
                <div class="main">
                  <a class="title" href={`/requests/artist/${hit.mbid}`}>{hit.name}</a>
                  <span class="meta">{[hit.type, hit.disambiguation].filter(Boolean).join(" · ")}</span>
                </div>
                <div class="side">
                  {#if hit.monitored}
                    <StatusChip tone="info" label={m.req_monitoring()} />
                  {:else if hit.requested}
                    <StatusChip tone="wait" label={m.req_monitor_pending()} />
                  {:else}
                    <button type="button" class="btn btn-quiet" onclick={() => monitorArtist(hit)}>{admin ? m.req_monitor() : m.req_monitor_request()}</button>
                  {/if}
                </div>
              </li>
            {/each}
          </ul>
        </section>
      {/if}

      {#if albums.length}
        <section>
          <h3 class="sub-title">{m.search_albums()}</h3>
          <div class="album-grid">
            {#each albums as album (album.mbid)}
              <ReleaseCard {album} showArtist {online} onchange={(s) => (album.status = s)} />
            {/each}
          </div>
        </section>
      {/if}

      {#if songs.length}
        <section>
          <h3 class="sub-title">{m.search_tracks()}</h3>
          <ul class="card rows">
            {#each songs as s (s.mbid)}
              {@const album = s.album}
              <li class="row song">
                {#if album}
                  <Cover albumId={0} hasCover={online} src={releaseCoverUrl(album.mbid)} size="48px" radius="10px" />
                {:else}
                  <NameTile name={s.title} size="48px" />
                {/if}
                <div class="main">
                  <span class="title" title={s.title}>{s.title}</span>
                  <span class="meta" title={songMeta(s)}>{songMeta(s)}</span>
                </div>
                <div class="side">
                  {#if s.lengthMs > 0}<span class="meta num">{duration(s.lengthMs)}</span>{/if}
                  {#if album?.status === "wanted"}
                    <StatusChip tone="info" label={m.req_status_wanted()} />
                  {:else if album?.status === "requested"}
                    <StatusChip tone="wait" label={m.req_status_requested()} />
                  {:else if album}
                    <button
                      type="button"
                      class="btn btn-secondary"
                      disabled={wishing !== null}
                      aria-label={(admin ? m.search_song_wish_aria : m.search_song_request_aria)({ album: album.title })}
                      onclick={() => wishAlbum(s)}
                    >
                      {admin ? m.search_song_wish() : m.search_song_request()}
                    </button>
                  {/if}
                </div>
              </li>
            {/each}
          </ul>
        </section>
      {/if}
    {/if}
  </div>
{/if}

<style>
  .beyond {
    margin-top: 48px;
    padding-top: 32px;
    border-top: 1px solid var(--fj-line);
  }
  header {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .beyond-title {
    font-size: 26px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  .hint {
    margin: 0;
    font-size: 14px;
  }
  .sub-title {
    font-size: 18px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  .skeleton {
    margin-top: 24px;
    pointer-events: none;
  }
  .sk {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .sk-cover {
    aspect-ratio: 1;
    border-radius: var(--fj-radius-cover);
    background: var(--fj-track);
  }
  .num {
    font-variant-numeric: tabular-nums;
  }
  .beyond :global(.row.song .side .btn) {
    height: 38px;
    padding: 0 16px;
    white-space: nowrap;
  }

  @media (max-width: 560px) {
    .beyond-title {
      font-size: 22px;
    }
    /* Cover and text first, the action under the text. */
    .beyond :global(.row) {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .beyond :global(.row .side) {
      grid-column: 2;
      justify-content: flex-start;
    }
  }
</style>
