<script lang="ts">
  // Albums that were deleted and are still in the trash. They can be restored.
  import { m } from "../../lib/paraglide/messages.js";
  import type { CleanupRemovedAlbum } from "../../lib/api";
  import { fileSize, number } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";

  let {
    items,
    disabled,
    onrestore,
  }: {
    items: CleanupRemovedAlbum[];
    disabled: boolean;
    onrestore: (id: number) => void;
  } = $props();

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium" }));
  const songs = (n: number) => (n === 1 ? m.cl_singles_songs_one() : m.cl_singles_songs({ n: number(n, prefs.locale) }));
</script>

<p class="muted small">{m.cl_albums_hint()}</p>
<ul>
  {#each items as a (a.id)}
    <li>
      <div class="body">
        <span class="title">{a.title}</span>
        <span class="muted small">{a.artist}</span>
        <span class="small num">{songs(a.tracks)} · {fileSize(a.bytes, prefs.locale)}</span>
        <span class="muted small num">
          {dateFmt.format(new Date(a.removedAt))}{#if a.removedBy}{" · "}{m.cl_albums_by({ name: a.removedBy })}{/if}
        </span>
      </div>
      <button type="button" class="btn btn-secondary" {disabled} aria-label={m.cl_albums_restore_aria({ title: a.title })} onclick={() => onrestore(a.id)}>
        {m.cl_albums_restore()}
      </button>
    </li>
  {/each}
</ul>

<style>
  p {
    margin: 0;
  }
  .small {
    font-size: 13px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px 16px;
    padding: 12px 4px;
    border-top: 1px solid var(--fj-line);
  }
  li:first-child {
    border-top: 0;
  }
  .body {
    flex: 1 1 200px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
    overflow-wrap: anywhere;
  }
  .title {
    font-weight: 600;
  }
</style>
