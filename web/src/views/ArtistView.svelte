<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, type ArtistDetail } from "../lib/api";
  import { player } from "../lib/player.svelte";
  import AlbumCard from "../components/AlbumCard.svelte";
  import Cover from "../components/Cover.svelte";
  import Icon from "../components/Icon.svelte";
  import MusicBrainzLink from "../components/MusicBrainzLink.svelte";
  import TrackRow from "../components/TrackRow.svelte";
  import NotFound from "./NotFound.svelte";

  let { id }: { id: number } = $props();

  let artist = $state<ArtistDetail | null>(null);
  let status = $state<"loading" | "ok" | "missing" | "error">("loading");
  let busy = $state(false);

  $effect(() => {
    const ctrl = new AbortController();
    status = "loading";
    api
      .artist(id, ctrl.signal)
      .then((a) => {
        artist = a;
        status = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        status = e.status === 404 ? "missing" : "error";
      });
    return () => ctrl.abort();
  });

  function longDuration(ms: number) {
    const mins = Math.round(ms / 60000);
    const h = Math.floor(mins / 60);
    return h ? m.duration_hm({ h: String(h), m: String(mins % 60) }) : m.duration_m({ m: String(mins) });
  }

  const years = $derived(
    artist?.firstYear ? (artist.firstYear === artist.lastYear ? `${artist.firstYear}` : `${artist.firstYear}–${artist.lastYear}`) : "",
  );

  async function playAll(shuffle: boolean) {
    if (!artist || busy) return;
    busy = true;
    try {
      const tracks = await api.artistTracks(artist.id);
      if (shuffle) player.shuffle(tracks, `artist:${artist.id}`);
      else player.playTracks(tracks, 0, `artist:${artist.id}`);
    } finally {
      busy = false;
    }
  }
</script>

{#if status === "missing"}
  <NotFound />
{:else if status === "error"}
  <div class="page"><p class="muted">{m.load_error()}</p></div>
{:else if artist}
  <div class="page">
    <header class="hero">
      <Cover
        albumId={artist.coverAlbumId ?? artist.id}
        hasCover={artist.coverAlbumId !== null}
        rev={artist.coverRev}
        size="clamp(140px, 18vw, 220px)"
        sizes="220px"
        radius="50%"
      />
      <div class="info">
        <h1 class="page-title">{artist.name}</h1>
        <p class="meta muted num">
          {m.album_count({ count: String(artist.albums.length) })} · {m.track_count({ count: String(artist.trackCount) })} · {longDuration(
            artist.durationMs,
          )}{years ? ` · ${years}` : ""}
          {#if artist.mbid}<span> ·&nbsp;</span><MusicBrainzLink kind="artist" mbid={artist.mbid} name={artist.name} />{/if}
        </p>
        {#if artist.genres.length}
          <ul class="genres">
            {#each artist.genres as g (g)}<li>{g}</li>{/each}
          </ul>
        {/if}
        <div class="actions">
          <button type="button" class="btn btn-primary" disabled={busy} onclick={() => playAll(false)}>
            <Icon name="play" size={16} />{m.play_all()}
          </button>
          <button type="button" class="btn btn-secondary" disabled={busy} onclick={() => playAll(true)}>
            <Icon name="shuffle" size={16} />{m.shuffle()}
          </button>
        </div>
      </div>
    </header>

    {#if artist.topTracks.length}
      <section>
        <h2 class="section-title">{artist.topScope === "you" ? m.top_you() : m.top_everyone()}</h2>
        <ol class="card list">
          {#each artist.topTracks as t, i (t.id)}
            <TrackRow track={t} onplay={() => player.playTracks(artist!.topTracks, i, `artist:${artist!.id}`)} />
          {/each}
        </ol>
      </section>
    {/if}

    {#if artist.albums.length}
      <section>
        <h2 class="section-title">{m.artist_albums()}</h2>
        <div class="album-grid">
          {#each artist.albums as album (album.id)}
            <AlbumCard {album} />
          {/each}
        </div>
      </section>
    {/if}

    {#if artist.appearsOn.length}
      <section>
        <h2 class="section-title">{m.appears_on()}</h2>
        <div class="album-grid">
          {#each artist.appearsOn as album (album.id)}
            <AlbumCard {album} />
          {/each}
        </div>
      </section>
    {/if}
  </div>
{/if}

<style>
  .hero {
    display: flex;
    align-items: center;
    gap: 36px;
    margin-bottom: 40px;
  }
  .info {
    display: flex;
    flex-direction: column;
    gap: 12px;
    min-width: 0;
  }
  .page-title {
    font-size: clamp(36px, 5vw, 64px);
    letter-spacing: -0.03em;
    line-height: 1;
    overflow-wrap: anywhere;
  }
  .meta {
    margin: 0;
    font-size: 16px;
  }
  .genres {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .genres li {
    background: var(--fj-tint);
    padding: 4px 12px;
    border-radius: 14px;
    font-size: 13px;
    font-weight: 600;
  }
  .actions {
    display: flex;
    gap: 8px;
    margin-top: 4px;
  }
  section {
    margin-bottom: 40px;
  }
  .section-title {
    margin-bottom: 16px;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 8px;
  }
  @media (max-width: 720px) {
    .hero {
      flex-direction: column;
      align-items: flex-start;
      gap: 20px;
    }
  }
</style>
