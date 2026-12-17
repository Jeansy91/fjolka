<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, ApiError, type AlbumDetail, type UpgradeState } from "../lib/api";
  import { covers } from "../lib/covers.svelte";
  import { retouch } from "../lib/retouch.svelte";
  import { toast } from "../lib/toast.svelte";
  import { duration } from "../lib/format";
  import { player } from "../lib/player.svelte";
  import { session } from "../lib/session.svelte";
  import Cover from "../components/Cover.svelte";
  import CoverPicker from "../components/CoverPicker.svelte";
  import RetouchDialog from "../components/RetouchDialog.svelte";
  import Icon from "../components/Icon.svelte";
  import TrackMenu from "../components/TrackMenu.svelte";
  import LikeButton from "../components/LikeButton.svelte";
  import AlbumCard from "../components/AlbumCard.svelte";
  import MusicBrainzLink from "../components/MusicBrainzLink.svelte";
  import NotFound from "./NotFound.svelte";

  let { id }: { id: number } = $props();

  let album = $state<AlbumDetail | null>(null);
  let status = $state<"loading" | "ok" | "missing" | "error">("loading");
  let picking = $state(false);
  let retouching = $state(false);

  // Only admins can retouch; ask once whether the optional service is there.
  $effect(() => {
    if (session.isAdmin) retouch.load();
  });

  // Admins can ask for a better copy of albums that were imported or scanned in a lower quality.
  let upgrade = $state<UpgradeState | null>(null);
  $effect(() => {
    upgrade = null;
    if (!session.isAdmin || !album?.releaseGroupMbid) return;
    const ctrl = new AbortController();
    api
      .albumUpgrade(album.id, ctrl.signal)
      .then((u) => (upgrade = u))
      .catch(() => {});
    return () => ctrl.abort();
  });
  async function askUpgrade() {
    if (!album) return;
    try {
      await api.requestUpgrade(album.id);
      toast.show(m.album_upgrade_started());
      upgrade = await api.albumUpgrade(album.id);
    } catch (e) {
      const code = e instanceof ApiError ? e.code : "";
      toast.show(
        code === "not_below_cutoff" ? m.album_upgrade_not_below() : code === "unknown_quality" ? m.album_upgrade_unknown() : code === "no_mbid" ? m.album_upgrade_no_mbid() : m.error_generic(),
      );
    }
  }

  async function restoreOriginal() {
    if (!album) return;
    try {
      const p = await api.retouchRestore(album.id);
      covers.set(album.id, p.rev);
      album.coverRev = p.rev;
      album.coverRetouched = false;
      toast.show(m.retouch_restored());
    } catch {
      toast.show(m.retouch_restore_failed());
    }
  }

  $effect(() => {
    const ctrl = new AbortController();
    status = "loading";
    api
      .album(id, ctrl.signal)
      .then((a) => {
        album = a;
        status = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        status = e.status === 404 ? "missing" : "error";
      });
    return () => ctrl.abort();
  });

  const multiDisc = $derived(album ? new Set(album.tracks.map((t) => t.discNo ?? 1)).size > 1 : false);
  const playingHere = $derived(player.current && album && player.current.album.id === album.id ? player.current.id : null);
</script>

{#if status === "missing"}
  <NotFound />
{:else if status === "error"}
  <div class="page"><p class="muted">{m.load_error()}</p></div>
{:else if album}
  <div class="page">
    <header class="album-head">
      <Cover albumId={album.id} hasCover={album.hasCover} rev={album.coverRev} size="clamp(160px, 22vw, 260px)" sizes="260px" radius="24px" alt={album.title} />
      <div class="info">
        <h1 class="page-title">{album.title}</h1>
        <p class="byline">
          <a href={`/artists/${album.artist.id}`}>{album.artist.name}</a>
          {#if album.year}<span class="muted"> · {album.year}</span>{/if}
          {#if album.genre}<span class="muted"> · {album.genre}</span>{/if}
          <span class="muted num"> · {m.track_count({ count: String(album.trackCount) })} · {duration(album.durationMs)}</span>
          {#if album.mbid}<span class="muted"> ·&nbsp;</span><MusicBrainzLink kind="release" mbid={album.mbid} name={album.title} />{/if}
        </p>
        <div class="actions">
          <button type="button" class="btn btn-primary" onclick={() => player.playTracks(album!.tracks, 0, `album:${album!.id}`)}>
            <Icon name="play" size={16} />
            {m.play_all()}
          </button>
          {#if upgrade?.possible}
            <button type="button" class="btn btn-secondary" title={m.album_upgrade_state({ format: upgrade.formatLabel, cutoff: upgrade.cutoff })} onclick={askUpgrade}>{m.album_upgrade_button()}</button>
          {:else if upgrade?.searching}
            <span class="muted small" role="status">{m.album_upgrade_searching()}</span>
          {/if}
          <TrackMenu
            tracks={album.tracks}
            label={album.title}
            onchangecover={session.isAdmin ? () => (picking = true) : undefined}
            onremovelogo={session.isAdmin && retouch.ready && album.hasCover && !album.coverRetouched ? () => (retouching = true) : undefined}
            onrestorecover={session.isAdmin && album.coverRetouched ? restoreOriginal : undefined}
          />
        </div>
      </div>
    </header>

    <ol class="tracks card">
      {#each album.tracks as t, i (t.id)}
        {#if multiDisc && (i === 0 || (album.tracks[i - 1].discNo ?? 1) !== (t.discNo ?? 1))}
          <li class="disc muted">{m.disc({ number: String(t.discNo ?? 1) })}</li>
        {/if}
        <li class="row">
          <button type="button" class="track" class:current={playingHere === t.id} onclick={() => player.playTracks(album!.tracks, i, `album:${album!.id}`)}>
            <span class="no num muted">{t.trackNo ?? "–"}</span>
            <span class="t">
              <span class="title">{t.title}</span>
              {#if t.artist.id !== album.artist.id}<span class="muted small">{t.artist.name}</span>{/if}
            </span>
            <span class="fmt muted small">{t.format.toUpperCase()}</span>
            <span class="num muted small">{duration(t.durationMs)}</span>
          </button>
          <LikeButton track={t} />
          <TrackMenu tracks={[t]} label={t.title} />
        </li>
      {/each}
    </ol>

    {#if album.moreByArtist.length}
      <section class="more">
        <h2 class="section-title">{m.more_by({ name: album.artist.name })}</h2>
        <div class="album-grid">
          {#each album.moreByArtist.slice(0, 6) as a (a.id)}
            <AlbumCard album={a} />
          {/each}
        </div>
      </section>
    {/if}
  </div>
{/if}

{#if picking && album}
  <CoverPicker
    albumId={album.id}
    title={album.title}
    hasRelease={album.releaseGroupMbid !== null}
    onclose={() => (picking = false)}
    onchanged={(c) => {
      if (album) {
        album.coverRev = c.coverRev;
        album.hasCover = c.hasCover;
        album.coverRetouched = false; // any pick replaces the retouched image
      }
    }}
  />
{/if}

{#if retouching && album}
  <RetouchDialog
    albumId={album.id}
    title={album.title}
    onclose={() => (retouching = false)}
    onchanged={(c) => {
      if (album && c.kind === "applied") {
        album.coverRev = c.coverRev;
        album.coverRetouched = true;
      }
    }}
  />
{/if}

<style>
  .album-head {
    display: flex;
    gap: 32px;
    align-items: flex-end;
    margin-bottom: 32px;
  }
  .info {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
  }
  .page-title {
    overflow-wrap: anywhere;
  }
  .byline {
    margin: 0;
    font-size: 16px;
  }
  .byline a {
    font-weight: 600;
  }
  .byline a:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .more {
    margin-top: 48px;
  }
  .more .section-title {
    margin-bottom: 16px;
  }
  .actions :global(.dots) {
    box-shadow: 0 0 0 1px var(--fj-line);
    color: var(--fj-text);
  }
  .actions {
    margin-top: 8px;
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .tracks {
    list-style: none;
    margin: 0;
    padding: 8px;
  }
  .disc {
    padding: 14px 12px 6px;
    font-size: 13px;
    font-weight: 600;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .track {
    flex: 1;
    min-width: 0;
    display: grid;
    grid-template-columns: 36px minmax(0, 1fr) auto 52px;
    align-items: center;
    gap: 12px;
    min-height: 52px;
    padding: 6px 12px;
    border: 0;
    border-radius: 14px;
    background: transparent;
    text-align: left;
  }
  .track:hover {
    background: var(--fj-bg);
  }
  .track.current {
    background: var(--fj-tint);
  }
  .track.current .title {
    font-weight: 700;
  }
  .no {
    text-align: right;
  }
  .t {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .title {
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .small {
    font-size: 13px;
  }
  .num.small {
    text-align: right;
  }
  @media (max-width: 720px) {
    .album-head {
      flex-direction: column;
      align-items: flex-start;
      gap: 20px;
    }
    .fmt {
      display: none;
    }
    .track {
      grid-template-columns: 28px minmax(0, 1fr) 48px;
    }
  }
</style>
