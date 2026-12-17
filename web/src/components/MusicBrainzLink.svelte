<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";

  // A small, quiet link to an entity's page on MusicBrainz.
  let { kind, mbid, name }: { kind: "artist" | "release" | "release-group"; mbid: string | null | undefined; name: string } = $props();
</script>

{#if mbid}
  <a
    class="mb muted"
    href={`https://musicbrainz.org/${kind}/${mbid}`}
    target="_blank"
    rel="noopener noreferrer"
    title={m.musicbrainz_open({ name })}
    aria-label={m.musicbrainz_open({ name })}>{m.musicbrainz_link()}</a
  >
{/if}

<style>
  .mb {
    font-size: 13px;
    font-weight: 600;
    white-space: nowrap;
  }
  .mb:hover {
    color: var(--fj-text);
    text-decoration: underline;
    text-underline-offset: 3px;
  }
</style>
