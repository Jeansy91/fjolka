<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import { api, releaseCoverUrl, type AcqAlbum } from "../../lib/api";
  import { resolveAlbum } from "../../lib/beyondSearch.svelte";
  import { player } from "../../lib/player.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { requests } from "../../lib/requests.svelte";
  import { session } from "../../lib/session.svelte";
  import Cover from "../library/Cover.svelte";
  import Icon from "../ui/Icon.svelte";

  // A release group from MusicBrainz: cover (the library's own when the
  // album is there), what it is, and what a person can do with it.
  let {
    album,
    showArtist = false,
    online = true,
    onchange,
  }: {
    album: AcqAlbum;
    showArtist?: boolean;
    /** False when the server does no online lookups: then there are no covers to fetch. */
    online?: boolean;
    /** Called with the new status after a successful request. */
    onchange?: (status: "wanted" | "requested") => void;
  } = $props();

  let busy = $state(false);

  // Something to tell the placeholder shapes apart.
  const seed = $derived([...(album.deezerId || album.mbid)].reduce((n, c) => (n * 31 + c.charCodeAt(0)) % 1000003, 7));
  const types = $derived([album.primaryType, ...album.secondaryTypes].filter(Boolean).join(" · "));
  const rest = $derived([album.year ? String(album.year) : "", types].filter(Boolean).join(" · "));
  const artistName = $derived(showArtist ? album.artist : "");
  const meta = $derived([artistName, rest].filter(Boolean).join(" · "));
  const artistHref = $derived(
    !artistName ? null : album.artistLibraryId ? `/artists/${album.artistLibraryId}` : album.artistMbid ? `/requests/artist/${album.artistMbid}` : null,
  );

  // Without one of its own the Cover Art Archive needs the MusicBrainz id.
  const cover = $derived(album.coverUrl || (album.mbid ? releaseCoverUrl(album.mbid) : undefined));

  async function request() {
    if (busy) return;
    busy = true;
    // A hit from Deezer is looked up at MusicBrainz first.
    if (!(await resolveAlbum(album))) {
      busy = false;
      return;
    }
    const req = await requests.submit("album", album.mbid, album.title);
    busy = false;
    if (req) onchange?.(req.status === "approved" ? "wanted" : "requested");
  }

  async function play() {
    if (busy || !album.library) return;
    busy = true;
    try {
      const a = await api.album(album.library.id);
      player.playTracks(a.tracks, 0, `album:${a.id}`);
    } catch {
      toast.show(m.load_error());
    } finally {
      busy = false;
    }
  }
</script>

<div class="release">
  <div class="art" class:away={album.status !== "library"}>
    <div class="img">
      {#if album.library}
        <a class="cover-link" href={`/albums/${album.library.id}`} tabindex="-1" aria-hidden="true">
          <Cover albumId={album.library.id} hasCover={album.library.hasCover} rev={album.library.coverRev} />
        </a>
      {:else}
        <Cover albumId={seed} hasCover={online && !!cover} src={cover} />
      {/if}
    </div>

    {#if album.status === "library"}
      <span class="badge round" title={m.req_in_library()} aria-label={m.req_in_library()} role="img"><Icon name="check" size={16} /></span>
      {#if album.library}
        <button type="button" class="fab play" disabled={busy} title={m.play()} aria-label={`${m.play()}: ${album.title}`} onclick={play}>
          {#if busy}<span class="spinner" aria-hidden="true"></span>{:else}<Icon name="play" size={18} />{/if}
        </button>
      {/if}
    {:else if album.status === "wanted"}
      <span class="badge pill info"><Icon name="download" size={14} />{m.req_status_wanted()}</span>
    {:else if album.status === "requested"}
      <span class="badge pill wait"><Icon name="clock" size={14} />{m.req_status_requested()}</span>
    {:else}
      {@const label = session.isAdmin ? m.req_btn_wish() : m.req_btn_request()}
      <button
        type="button"
        class="fab add"
        disabled={busy}
        aria-busy={busy}
        title={label}
        aria-label={session.isAdmin ? m.req_btn_wish_aria({ title: album.title }) : m.req_btn_request_aria({ title: album.title })}
        onclick={request}
      >
        {#if busy}<span class="spinner" aria-hidden="true"></span>{:else}<Icon name="plus" size={18} />{/if}
        <span class="lbl" aria-hidden="true">{label}</span>
      </button>
    {/if}
  </div>
  <div class="text">
    {#if album.library}
      <a class="name" href={`/albums/${album.library.id}`}>{album.title}</a>
    {:else}
      <span class="name" title={album.title}>{album.title}</span>
    {/if}
    <span class="facts" title={meta}>
      {#if artistHref}<a class="artist" href={artistHref}>{artistName}</a>{rest ? " · " + rest : ""}{:else}{meta}{/if}
    </span>
  </div>
</div>

<style>
  .release {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .art {
    position: relative;
  }
  .img {
    border-radius: var(--fj-radius-cover);
    overflow: hidden;
    transition: filter 0.2s;
  }
  .away .img {
    filter: saturate(0.6) opacity(0.85);
  }
  .away:hover .img,
  .away:focus-within .img {
    filter: none;
  }
  .cover-link {
    display: block;
  }
  .badge {
    position: absolute;
    top: 8px;
    left: 8px;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    box-shadow: 0 2px 8px rgb(0 0 0 / 0.25);
  }
  .badge.round {
    width: 28px;
    height: 28px;
    justify-content: center;
    border-radius: 50%;
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .badge.pill {
    height: 28px;
    padding: 0 11px 0 9px;
    border-radius: 14px;
    font-size: 13px;
    font-weight: 600;
    white-space: nowrap;
    color: var(--fj-text);
  }
  .badge.info {
    background: var(--fj-tint);
  }
  .badge.wait {
    background: var(--fj-alt-tint);
  }
  .fab {
    position: absolute;
    right: 8px;
    bottom: 8px;
    min-width: 44px;
    height: 44px;
    padding: 0;
    border: 0;
    border-radius: 22px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 0;
    background: var(--fj-block);
    color: var(--fj-on-block);
    box-shadow: 0 2px 10px rgb(0 0 0 / 0.3);
    transition:
      transform 0.15s,
      padding 0.2s,
      gap 0.2s,
      filter 0.15s;
  }
  .fab:focus-visible {
    outline: 3px solid var(--fj-text);
    outline-offset: 2px;
    box-shadow:
      0 0 0 2px var(--fj-surface),
      0 2px 10px rgb(0 0 0 / 0.3);
  }
  .fab:disabled {
    cursor: progress;
    opacity: 0.85;
  }
  .lbl {
    display: inline-block;
    max-width: 0;
    overflow: hidden;
    white-space: nowrap;
    font-size: 14px;
    font-weight: 600;
    transition: max-width 0.2s;
  }
  .spinner {
    width: 18px;
    height: 18px;
    border-radius: 50%;
    border: 2px solid currentColor;
    border-right-color: transparent;
    animation: spin 0.8s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  @media (hover: hover) {
    .play {
      transform: scale(0.92);
      opacity: 0.9;
    }
    .art:hover .play,
    .play:focus-visible {
      transform: scale(1);
      opacity: 1;
    }
    .play:hover:not(:disabled) {
      transform: scale(1.08);
      filter: brightness(1.08);
    }
    .art:hover .add:not(:disabled),
    .add:focus-visible {
      padding: 0 16px 0 12px;
      gap: 6px;
    }
    .art:hover .add .lbl,
    .add:focus-visible .lbl {
      max-width: 110px;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .fab,
    .lbl,
    .img {
      transition: none;
    }
    .spinner {
      animation-duration: 2s;
    }
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }
  .name {
    font-size: 15px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  a.name:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .facts a:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .facts {
    font-size: 14px;
    color: var(--fj-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
