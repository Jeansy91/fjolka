<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { player } from "../lib/player.svelte";
  import { duration } from "../lib/format";
  import Cover from "./Cover.svelte";

  const items = $derived(player.upNext.slice(0, 30));
</script>

<aside class="card upnext">
  <div class="head">
    <h2>{m.up_next()}</h2>
    <span class="muted small">{m.radio_off()}</span>
  </div>
  {#if items.length === 0}
    <p class="muted">{m.up_next_empty()}</p>
  {:else}
    <ol>
      {#each items as t, i (player.index + 1 + i)}
        <li>
          <button type="button" onclick={() => player.playAt(player.index + 1 + i)}>
            <Cover albumId={t.album.id} hasCover={t.hasCover} size="48px" radius="12px" />
            <span class="meta">
              <span class="title">{t.title}</span>
              <span class="muted small">{t.artist.name}</span>
            </span>
            <span class="muted small num">{duration(t.durationMs)}</span>
          </button>
        </li>
      {/each}
    </ol>
  {/if}
</aside>

<style>
  .upnext {
    border-radius: 24px;
    padding: 22px;
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
    align-self: start;
    position: sticky;
    top: calc(var(--fj-header-h) + 28px);
    max-height: calc(100vh - var(--fj-header-h) - var(--fj-player-h) - 56px);
    overflow-y: auto;
  }
  .head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  h2 {
    font-size: 18px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  .small {
    font-size: 13px;
  }
  p {
    margin: 0;
  }
  ol {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  button {
    width: calc(100% + 12px);
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 60px;
    padding: 6px;
    margin: 0 -6px;
    border: 0;
    border-radius: 14px;
    background: transparent;
    text-align: left;
  }
  button:hover {
    background: var(--fj-tint);
  }
  .meta {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .title {
    font-size: 15px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .meta .muted {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
