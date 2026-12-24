<script lang="ts">
  // The picture of an artist who is not in the library: Deezer's when there is
  // one and it loads, else the tile with the first letter.
  import NameTile from "../library/NameTile.svelte";

  let { name, imageUrl, size = "48px" }: { name: string; imageUrl?: string; size?: string } = $props();

  let failed = $state<string | null>(null);
</script>

{#if imageUrl && failed !== imageUrl}
  <img src={imageUrl} alt="" loading="lazy" decoding="async" style:width={size} style:height={size} onerror={() => (failed = imageUrl!)} />
{:else}
  <NameTile {name} {size} />
{/if}

<style>
  img {
    border-radius: 50%;
    object-fit: cover;
    flex-shrink: 0;
  }
</style>
