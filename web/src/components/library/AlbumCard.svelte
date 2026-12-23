<script lang="ts">
  import type { Album } from "../../lib/api";
  import Cover from "./Cover.svelte";

  let { album }: { album: Album } = $props();
</script>

<a class="album" href={`/albums/${album.id}`}>
  <Cover albumId={album.id} hasCover={album.hasCover} rev={album.coverRev} />
  <span class="title">{album.title}</span>
  <span class="artist">{album.artist.name}{album.year ? ` · ${album.year}` : ""}</span>
</a>

<style>
  .album {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .title {
    font-size: 15px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .artist {
    font-size: 14px;
    color: var(--fj-muted);
    margin-top: -6px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .album:hover .title {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
</style>
