<script lang="ts">
  // What was wished for: the album's cover or the artist's initial.
  import { releaseCoverUrl, type AcqRequest } from "../../lib/api";
  import Cover from "../library/Cover.svelte";
  import NameTile from "../library/NameTile.svelte";

  let { request: r, online }: { request: AcqRequest; online: boolean } = $props();
</script>

{#if r.kind === "album" && r.releaseGroupMbid}
  <Cover albumId={r.id} hasCover={online} src={releaseCoverUrl(r.releaseGroupMbid)} size="48px" radius="12px" />
{:else}
  <NameTile name={r.title} size="48px" />
{/if}
