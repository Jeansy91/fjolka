<script lang="ts">
  // The songs rated thumbs down, to take them back.
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, type Track } from "../lib/api";
  import { player } from "../lib/player.svelte";
  import LoadMore from "../components/ui/LoadMore.svelte";
  import TrackRow from "../components/library/TrackRow.svelte";
  import VirtualList from "../components/ui/VirtualList.svelte";

  let songs = $state<Track[]>([]);
  let next = $state<string | undefined>(undefined);
  let loading = $state(false);
  let done = $state(false);
  let failed = $state(false);

  async function loadMore() {
    if (loading || done) return;
    loading = true;
    try {
      const page = await api.dislikes(next);
      songs.push(...page.items);
      next = page.next;
      done = !next;
    } catch {
      failed = true;
    } finally {
      loading = false;
    }
  }

  $effect(() => untrack(() => void loadMore()));
</script>

<div class="page">
  <h1 class="page-title">{m.disliked_title()}</h1>
  <p class="muted lead">{m.disliked_lead()}</p>

  {#if done && !songs.length}
    <p class="muted empty">{m.disliked_empty()}</p>
  {:else}
    <VirtualList items={songs} key={(t) => t.id} tag="ol" frame="card" class="disliked-list">
      {#snippet item(t, i)}
        <TrackRow track={t} dislike="always" onplay={() => player.playTracks(songs, i, "disliked")} />
      {/snippet}
    </VirtualList>
  {/if}

  {#if failed}
    <p class="muted">
      {m.load_error()}
      <button
        type="button"
        class="btn btn-secondary"
        onclick={() => {
          failed = false;
          loadMore();
        }}>{m.retry()}</button
      >
    </p>
  {:else if !done}
    <LoadMore onvisible={loadMore} {loading} />
  {/if}
</div>

<style>
  .lead {
    margin: 8px 0 24px;
    font-size: 16px;
  }
  :global(.disliked-list) {
    list-style: none;
    margin: 0;
    padding: 8px;
  }
  .empty {
    font-size: 16px;
  }
</style>
