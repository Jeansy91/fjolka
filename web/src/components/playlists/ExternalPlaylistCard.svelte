<script lang="ts">
  // A playlist at another service, the sibling of PlaylistCard: takes it over, or opens it
  // when this person has done that already.
  import { m } from "../../lib/paraglide/messages.js";
  import type { ExternalPlaylist } from "../../lib/api";
  import Icon from "../ui/Icon.svelte";

  let {
    playlist,
    onimport,
    showService = true,
  }: {
    playlist: ExternalPlaylist;
    onimport: () => void;
    /** Off where the heading names the service already. */
    showService?: boolean;
  } = $props();

  let brokenUrl = $state("");
  const imported = $derived(playlist.playlistId > 0);
  const meta = $derived(
    [playlist.owner, playlist.trackCount > 0 ? m.track_count({ count: String(playlist.trackCount) }) : ""].filter(Boolean).join(" · "),
  );
</script>

{#snippet content()}
  <span class="wrap">
    {#if playlist.imageUrl && brokenUrl !== playlist.imageUrl}
      <img src={playlist.imageUrl} alt="" loading="lazy" referrerpolicy="no-referrer" onerror={() => (brokenUrl = playlist.imageUrl)} />
    {:else}
      <span class="fallback"><Icon name="disc" size={40} /></span>
    {/if}
    <span class="chips">
      {#if showService}<span class="chip">{playlist.providerName}</span>{/if}
      {#if imported}<span class="chip"><Icon name="check" size={14} />{m.search_external_imported()}</span>{/if}
    </span>
  </span>
  <span class="text">
    <span class="title" title={playlist.name}>{playlist.name}</span>
    <span class="sub">{meta || "\u00a0"}</span>
  </span>
{/snippet}

{#if imported}
  <a class="card-ext" href={`/playlists/${playlist.playlistId}`}>{@render content()}</a>
{:else}
  <button type="button" class="card-ext" aria-label={m.search_external_take({ name: playlist.name, service: playlist.providerName })} onclick={onimport}>
    {@render content()}
  </button>
{/if}

<style>
  .card-ext {
    display: flex;
    flex-direction: column;
    justify-content: flex-start;
    gap: 10px;
    width: 100%;
    min-width: 0;
    padding: 10px 10px 14px;
    border: 0;
    border-radius: 26px;
    background: var(--fj-surface);
    box-shadow: 0 0 0 1px var(--fj-line);
    color: var(--fj-text);
    text-align: left;
  }
  .card-ext:focus-visible {
    outline: 3px solid var(--fj-text);
    outline-offset: -1px;
  }
  .wrap {
    position: relative;
    display: block;
    width: 100%;
    aspect-ratio: 1;
  }
  img,
  .fallback {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    border-radius: 18px;
  }
  img {
    display: block;
    object-fit: cover;
  }
  .fallback {
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--fj-alt-tint);
    color: var(--fj-muted);
  }
  .chips {
    position: absolute;
    left: 8px;
    right: 8px;
    top: 8px;
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .chip {
    height: 26px;
    max-width: 100%;
    padding: 0 10px;
    border-radius: 13px;
    background: color-mix(in srgb, var(--fj-surface) 88%, transparent);
    font-size: 13px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    white-space: nowrap;
    overflow: hidden;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 0 6px;
    width: 100%;
    min-width: 0;
  }
  .title,
  .sub {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .title {
    font-size: 17px;
    font-weight: 700;
    letter-spacing: -0.01em;
  }
  .sub {
    font-size: 14px;
    color: var(--fj-muted);
    font-variant-numeric: tabular-nums;
  }
</style>
