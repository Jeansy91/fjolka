<script lang="ts">
  // One taken-over list in the "Übernahmen" overview: where it comes from, how many songs are here, what is
  // still going on, and the controls (sync, match now).
  import { m } from "../../lib/paraglide/messages.js";
  import type { PlaylistImport } from "../../lib/api";
  import { prefs } from "../../lib/prefs.svelte";
  import Icon from "../ui/Icon.svelte";
  import StatusChip from "../ui/StatusChip.svelte";
  import Switch from "../ui/Switch.svelte";

  let {
    imp,
    onsync,
    onnow,
  }: { imp: PlaylistImport; onsync: (on: boolean) => void; onnow: () => void } = $props();

  const c = $derived(imp.counts);
  const name = $derived(imp.favorites ? m.lib_fav_name({ service: imp.providerName }) : imp.sourceName || imp.providerName);
  const href = $derived(imp.playlistId ? `/playlists/${imp.playlistId}` : `/playlists/imports/${imp.id}`);
  const when = $derived(
    imp.lastSyncedAt ? new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }).format(new Date(imp.lastSyncedAt)) : "",
  );
  const id = $derived(`imp-sync-${imp.id}`);
</script>

<li class="row">
  <a class="main" {href}>
    <span class="cover" class:liked={imp.favorites} aria-hidden="true">
      {#if imp.imageUrl && !imp.favorites}<img src={imp.imageUrl} alt="" loading="lazy" referrerpolicy="no-referrer" />{:else}<Icon name={imp.favorites ? "heart" : "disc"} size={22} />{/if}
    </span>
    <span class="text">
      <span class="name">{name}</span>
      <span class="muted meta num">
        {imp.providerName} · {m.pimport_have({ have: String(c.matched), total: String(imp.total) })}
        {#if c.queued || c.resolving || c.pending}· {m.pimport_loading({ count: String(c.queued + c.resolving + c.pending) })}{/if}
        {#if c.missing}· {m.pimport_missing({ count: String(c.missing) })}{/if}
      </span>
      <span class="chips">
        {#if imp.working}<StatusChip tone="wait" label={m.pimport_working()} />{:else if imp.lastError}<StatusChip tone="muted" label={m.ovw_failed()} />{:else if imp.refreshable && imp.sync && when}<StatusChip tone="info" label={m.pimport_synced({ date: when })} />{/if}
        {#if imp.likeSongs}<StatusChip tone="ok" label={m.ovw_likes({ count: String(imp.liked) })} />{/if}
        {#if !imp.playlistId}<StatusChip tone="muted" label={m.ovw_no_playlist()} />{/if}
      </span>
    </span>
  </a>
  {#if imp.refreshable}
    <div class="ctl">
      <span class="sw">
        <span class="small" id={id}>{m.pimport_sync()}</span>
        <Switch checked={imp.sync} labelledby={id} onchange={onsync} />
      </span>
      <button type="button" class="btn btn-secondary" disabled={imp.working} onclick={onnow}><Icon name="restore" size={16} />{m.pimport_menu_now()}</button>
    </div>
  {/if}
</li>

<style>
  .row {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 10px 10px;
    border-radius: 22px;
    background: var(--fj-surface);
  }
  .main {
    display: flex;
    align-items: center;
    gap: 14px;
    min-height: 64px;
    padding: 4px;
    border-radius: 18px;
    color: inherit;
    text-decoration: none;
  }
  .cover {
    width: 56px;
    height: 56px;
    flex-shrink: 0;
    border-radius: 12px;
    background: var(--fj-alt-tint);
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
    overflow: hidden;
  }
  .cover.liked {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .cover img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .name {
    font-weight: 700;
    font-size: 16px;
    overflow-wrap: anywhere;
  }
  .meta {
    font-size: 13.5px;
    line-height: 1.4;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .ctl {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px 16px;
    padding: 0 4px;
  }
  .sw {
    display: inline-flex;
    align-items: center;
    gap: 12px;
  }
  .small {
    font-size: 14px;
    font-weight: 600;
  }
</style>
