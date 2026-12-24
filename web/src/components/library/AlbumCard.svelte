<script lang="ts">
  import type { Album } from "../../lib/api";
  import { prefs } from "../../lib/prefs.svelte";
  import Cover from "./Cover.svelte";
  import { downloads } from "../../lib/downloads.svelte";
  import OnDevice from "./OnDevice.svelte";
  import LosslessTag from "./LosslessTag.svelte";

  let { album }: { album: Album } = $props();
</script>

<a class="album" href={`/albums/${album.id}`}>
  <span class="art">
    <Cover albumId={album.id} hasCover={album.hasCover} rev={album.coverRev} />
    {#if downloads.complete("album", album.id)}<span class="kept"><OnDevice size={22} /></span>{/if}
  </span>
  <span class="title">{album.title}</span>
  <span class="sub">
    <!-- The artist is shortened first; the year is never cut in the middle. -->
    <span class="by"><span class="artist">{album.artist.name}</span>{#if album.year}<span class="year">{` · ${album.year}`}</span>{/if}</span>
    {#if prefs.tagged(album)}<LosslessTag />{/if}
  </span>
</a>

<style>
  .album {
    container-type: inline-size;
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .art {
    position: relative;
    display: block;
  }
  .kept {
    position: absolute;
    right: 8px;
    bottom: 8px;
    display: flex;
  }
  .title {
    font-size: 15px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* The line is taller than the tag, so cards with and without it match. */
  .sub {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-top: -6px;
    min-width: 0;
  }
  .by {
    display: flex;
    min-width: 0;
    font-size: 14px;
    color: var(--fj-muted);
  }
  .artist {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .year {
    flex-shrink: 0;
    /* Keeps the space before the dot. */
    white-space: pre;
  }
  /* Narrow cards have no room for all three; the year gives way to the tag.
     The cover stays free of badges. */
  @container (max-width: 160px) {
    .sub:has(:global(.lossless)) .year {
      display: none;
    }
  }
  .album:hover .title {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
</style>
