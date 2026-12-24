<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import { releaseCoverUrl, type AcqSongHit } from "../../lib/api";
  import { openBeyondSearch, resolveAlbum, type BeyondSearch } from "../../lib/beyondSearch.svelte";
  import { duration } from "../../lib/format";
  import { matchesTitle } from "../../lib/match";
  import { requests } from "../../lib/requests.svelte";
  import type { Merged } from "../../lib/searchMerge";
  import { session } from "../../lib/session.svelte";
  import { searchPath, type SearchType } from "../../lib/router.svelte";
  import Cover from "../library/Cover.svelte";
  import NameTile from "../library/NameTile.svelte";
  import ArtistHitRows from "./ArtistHitRows.svelte";
  import ReleaseCard from "./ReleaseCard.svelte";
  import StatusChip from "../ui/StatusChip.svelte";
  import "./requests.css";
  import { fitColumns } from "../../lib/tiles";

  // What Deezer and MusicBrainz know for the search text and the library doesn't
  // have: artists, albums and songs, each with a way to wish for them. Without
  // acquisition, offline, or when both fail, nothing is shown.
  let {
    q,
    type = "all",
    busy = $bindable(false),
    count = $bindable(0),
  }: {
    q: string;
    /** The chip of the search page: all is a short overview, a kind shows more of it. */
    type?: SearchType;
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

  const apiType = { artists: "artists", albums: "albums", songs: "tracks" } as const;
  let search = $state.raw<BeyondSearch | null>(null);

  $effect(() => {
    const text = q.trim();
    const kind = type === "all" ? undefined : apiType[type];
    search = available && text ? openBeyondSearch(text, kind ? { kind, limit: 10 } : { songs: true }) : null;
  });
  const pending = $derived(!!search?.pending);

  // The library's own results show what is already there.
  const foundArtists = $derived((search?.artists ?? []).filter((a) => a.libraryId === null));
  const foundAlbums = $derived((search?.albums ?? []).filter((a) => a.status !== "library"));
  const foundSongs = $derived((search?.songs ?? []).filter((s) => s.libraryTrackId === null && s.album?.status !== "library"));
  // The overview is short: three artists, one row of albums, five songs.
  const overview = $derived(type === "all");
  let rowWidth = $state(0);
  const cols = $derived(Math.max(6, fitColumns(rowWidth)));
  const artists = $derived(type === "all" || type === "artists" ? (overview ? foundArtists.slice(0, 3) : foundArtists) : []);
  const albums = $derived(type === "all" || type === "albums" ? (overview ? foundAlbums.slice(0, cols) : foundAlbums) : []);
  const songs = $derived(type === "all" || type === "songs" ? (overview ? foundSongs.slice(0, 5) : foundSongs) : []);
  const total = $derived(artists.length + albums.length + songs.length);
  // What is still missing, while something is shown already.
  const missing = $derived(!pending || !total ? "" : search?.pendingMusicBrainz ? m.search_still_musicbrainz() : m.search_still_searching());

  // The albums and songs chips only match titles, so "Show all" needs more
  // title matches than the overview shows.
  const titleMatches = (list: { title: string }[]) => list.filter((x) => matchesTitle(q, x.title)).length;

  $effect(() => {
    busy = !ready || pending;
    count = total;
  });

  let wishing = $state<string | null>(null);
  async function wishAlbum(song: Merged<AcqSongHit>) {
    const album = song.album;
    const current = search;
    if (!album || !current || wishing) return;
    wishing = song.key;
    // A hit from Deezer is looked up at MusicBrainz first.
    const req = (await resolveAlbum(album, album.artist || song.artist)) ? await requests.submit("album", album.mbid, album.title) : null;
    wishing = null;
    // The same album may be behind more than one song or album hit.
    if (req) current.markAlbum(album, req.status === "approved" ? "wanted" : "requested");
  }

  const songMeta = (s: AcqSongHit) => [s.artist, s.album?.title, s.album?.year ? String(s.album.year) : ""].filter(Boolean).join(" · ");
</script>

{#snippet sub(kind: SearchType, title: string, more: boolean)}
  {#if overview}
    <div class="head">
      <h3 class="sub-title">{title}</h3>
      {#if more}
        <a class="all-link" href={searchPath(q, kind)} aria-label={m.search_show_all_aria({ kind: title })}>{m.search_show_all()}</a>
      {/if}
    </div>
  {/if}
{/snippet}

{#if available && (pending || total > 0)}
  <div class="req beyond" aria-busy={pending}>
    <header>
      <div class="titles">
        <h2 class="beyond-title">{m.search_beyond_title()}</h2>
        <p class="muted still" aria-live="polite">{missing}</p>
      </div>
      <p class="muted lead">{m.search_beyond_hint()}</p>
    </header>

    {#if pending && !total}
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
          {@render sub("artists", m.search_artists(), foundArtists.length > artists.length)}
          <ArtistHitRows hits={artists} />
        </section>
      {/if}

      {#if albums.length}
        <section>
          {@render sub("albums", m.search_albums(), titleMatches(foundAlbums) > albums.length)}
          <div class={overview ? "tile-row" : "album-grid"} bind:clientWidth={rowWidth} style:--cols={cols}>
            {#each albums as album (album.key)}
              <ReleaseCard {album} showArtist {online} onchange={(s) => search?.markAlbum(album, s)} />
            {/each}
          </div>
        </section>
      {/if}

      {#if songs.length}
        <section>
          {@render sub("songs", m.search_tracks(), titleMatches(foundSongs) > songs.length)}
          <ul class="card rows">
            {#each songs as s (s.key)}
              {@const album = s.album}
              <li class="row song">
                {#if album}
                  {@const cover = album.coverUrl || (album.mbid ? releaseCoverUrl(album.mbid) : undefined)}
                  <Cover albumId={0} hasCover={online && !!cover} src={cover} size="48px" radius="10px" />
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
                      aria-busy={wishing === s.key}
                      aria-label={(admin ? m.search_song_wish_aria : m.search_song_request_aria)({ album: album.title })}
                      onclick={() => wishAlbum(s)}
                    >
                      {#if wishing === s.key}<span class="lookup-spinner" aria-hidden="true"></span>{/if}{admin ? m.search_song_wish() : m.search_song_request()}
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
  .titles {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0 16px;
  }
  .still {
    margin: 0;
    font-size: 14px;
  }
  .lead {
    margin: 0;
    font-size: 14px;
  }
  .head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 16px;
  }
  .all-link {
    font-size: 14px;
    font-weight: 600;
    color: var(--fj-muted);
    white-space: nowrap;
  }
  .all-link:hover {
    color: var(--fj-text);
    text-decoration: underline;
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
