<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { releaseCoverUrl, type AcqAlbum } from "../lib/api";
  import { requests } from "../lib/requests.svelte";
  import { session } from "../lib/session.svelte";
  import Cover from "./Cover.svelte";
  import StatusChip from "./StatusChip.svelte";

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
  const seed = $derived([...album.mbid].reduce((n, c) => (n * 31 + c.charCodeAt(0)) % 1000003, 7));
  const types = $derived([album.primaryType, ...album.secondaryTypes].filter(Boolean).join(" · "));
  const meta = $derived([showArtist ? album.artist : "", album.year ? String(album.year) : "", types].filter(Boolean).join(" · "));

  async function request() {
    if (busy) return;
    busy = true;
    const req = await requests.submit("album", album.mbid, album.title);
    busy = false;
    if (req) onchange?.(req.status === "approved" ? "wanted" : "requested");
  }
</script>

<div class="release">
  {#if album.library}
    <a class="cover-link" href={`/albums/${album.library.id}`} tabindex="-1" aria-hidden="true">
      <Cover albumId={album.library.id} hasCover={album.library.hasCover} rev={album.library.coverRev} />
    </a>
  {:else}
    <Cover albumId={seed} hasCover={online} src={releaseCoverUrl(album.mbid)} />
  {/if}
  <div class="text">
    {#if album.library}
      <a class="title" href={`/albums/${album.library.id}`}>{album.title}</a>
    {:else}
      <span class="title" title={album.title}>{album.title}</span>
    {/if}
    <span class="meta" title={meta}>{meta}</span>
  </div>
  <div class="action">
    {#if album.status === "library"}
      <StatusChip tone="ok" label={m.req_in_library()} />
    {:else if album.status === "wanted"}
      <StatusChip tone="info" label={m.req_status_wanted()} />
    {:else if album.status === "requested"}
      <StatusChip tone="wait" label={m.req_status_requested()} />
    {:else}
      <button
        type="button"
        class="btn btn-secondary"
        disabled={busy}
        aria-label={session.isAdmin ? m.req_btn_wish_aria({ title: album.title }) : m.req_btn_request_aria({ title: album.title })}
        onclick={request}
      >
        {session.isAdmin ? m.req_btn_wish() : m.req_btn_request()}
      </button>
    {/if}
  </div>
</div>

<style>
  .release {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .cover-link {
    display: block;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }
  .title {
    font-size: 15px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  a.title:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .meta {
    font-size: 14px;
    color: var(--fj-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .action {
    min-height: 44px;
    display: flex;
    align-items: center;
  }
  .action .btn {
    width: 100%;
  }
</style>
