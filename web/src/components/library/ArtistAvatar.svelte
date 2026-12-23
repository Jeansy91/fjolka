<script lang="ts">
  import { artistImageSrcset, artistImageUrl, type Artist } from "../../lib/api";
  import Cover from "./Cover.svelte";

  // Round picture of an artist: the photo when there is one, else the cover
  // of one of their albums, else the geometric placeholder.
  let {
    artist,
    size = "100%",
    sizes,
    alt = "",
  }: { artist: Pick<Artist, "id" | "coverAlbumId" | "coverRev" | "hasImage" | "imageRev">; size?: string; sizes?: string; alt?: string } = $props();
</script>

{#if artist.hasImage}
  <Cover
    albumId={artist.id}
    hasCover
    {size}
    {sizes}
    {alt}
    radius="50%"
    src={artistImageUrl(artist.id, 256, artist.imageRev)}
    srcset={artistImageSrcset(artist.id, artist.imageRev)}
  />
{:else}
  <Cover albumId={artist.coverAlbumId ?? artist.id} hasCover={artist.coverAlbumId !== null} rev={artist.coverRev} {size} {sizes} {alt} radius="50%" />
{/if}
