<script lang="ts">
  // Artists found beyond the library, on the search page and the wishes page.
  // Hits from Deezer have no MusicBrainz id yet: it is looked up when the
  // person opens or monitors one.
  import { m } from "../../lib/paraglide/messages.js";
  import type { AcqArtistHit, AcqRequest } from "../../lib/api";
  import { resolveArtist } from "../../lib/beyondSearch.svelte";
  import { router } from "../../lib/router.svelte";
  import type { Merged } from "../../lib/searchMerge";
  import { session } from "../../lib/session.svelte";
  import StatusChip from "../ui/StatusChip.svelte";
  import ArtistHitImage from "./ArtistHitImage.svelte";
  import MonitorDialog from "./MonitorDialog.svelte";

  let {
    hits,
    discography = false,
    onmonitored,
  }: {
    hits: Merged<AcqArtistHit>[];
    /** The wishes page also links the library and offers the discography as a button. */
    discography?: boolean;
    onmonitored?: () => void;
  } = $props();

  const admin = $derived(session.isAdmin);

  // The hit and button that waits for the lookup.
  let busy = $state<{ key: string; action: "open" | "discography" | "monitor" } | null>(null);
  let asking = $state<AcqArtistHit | null>(null);
  let gone = false;
  $effect(() => () => void (gone = true));

  const href = (hit: AcqArtistHit) => `/requests/artist/${hit.mbid}`;

  async function resolve(hit: Merged<AcqArtistHit>, action: "open" | "discography" | "monitor") {
    if (busy) return;
    const from = location.pathname + location.search;
    busy = { key: hit.key, action };
    const found = await resolveArtist(hit);
    busy = null;
    // Whoever has moved on in the meantime stays where they are.
    if (!found || gone || from !== location.pathname + location.search) return;
    if (action !== "monitor") router.go(href(hit));
    else if (!hit.monitored && !hit.requested) asking = hit;
  }

  function monitored(hit: AcqArtistHit, req: AcqRequest) {
    if (req.status === "approved") hit.monitored = true;
    else hit.requested = true;
    onmonitored?.();
  }

  const waits = (hit: Merged<AcqArtistHit>, action: string) => busy?.key === hit.key && busy.action === action;
</script>

<ul class="card rows">
  {#each hits as hit (hit.key)}
    <li class="row">
      <ArtistHitImage name={hit.name} imageUrl={hit.imageUrl} />
      <div class="main">
        {#if hit.mbid}
          <a class="title" href={href(hit)}>{hit.name}</a>
        {:else}
          <button type="button" class="title plain" aria-busy={waits(hit, "open")} disabled={busy !== null} onclick={() => resolve(hit, "open")}>
            {#if waits(hit, "open")}<span class="lookup-spinner" aria-hidden="true"></span>{/if}{hit.name}
          </button>
        {/if}
        <span class="meta">{[hit.type, hit.disambiguation].filter(Boolean).join(" · ")}</span>
      </div>
      <div class="side">
        {#if discography && hit.libraryId !== null}
          <a class="chip-link" href={`/artists/${hit.libraryId}`}><StatusChip tone="ok" label={m.req_in_library()} /></a>
        {/if}
        {#if hit.monitored}
          <StatusChip tone="info" label={m.req_monitoring()} />
        {:else if hit.requested}
          <StatusChip tone="wait" label={m.req_monitor_pending()} />
        {/if}
        {#if discography}
          {#if hit.mbid}
            <a class="btn btn-secondary" href={href(hit)} aria-label={m.req_open_discography_aria({ name: hit.name })}>{m.req_open_discography()}</a>
          {:else}
            <button
              type="button"
              class="btn btn-secondary"
              aria-label={m.req_open_discography_aria({ name: hit.name })}
              aria-busy={waits(hit, "discography")}
              disabled={busy !== null}
              onclick={() => resolve(hit, "discography")}
            >
              {#if waits(hit, "discography")}<span class="lookup-spinner" aria-hidden="true"></span>{/if}{m.req_open_discography()}
            </button>
          {/if}
        {/if}
        {#if !hit.monitored && !hit.requested}
          <button
            type="button"
            class="btn btn-quiet"
            aria-busy={waits(hit, "monitor")}
            disabled={busy !== null}
            onclick={() => (hit.mbid ? (asking = hit) : resolve(hit, "monitor"))}
          >
            {#if waits(hit, "monitor")}<span class="lookup-spinner" aria-hidden="true"></span>{/if}{admin ? m.req_monitor() : m.req_monitor_request()}
          </button>
        {/if}
      </div>
    </li>
  {/each}
</ul>

{#if asking}
  {@const hit = asking}
  <MonitorDialog mbid={hit.mbid} name={hit.name} onclose={() => (asking = null)} ondone={(req) => monitored(hit, req)} />
{/if}

<style>
  .plain {
    border: 0;
    padding: 0;
    background: transparent;
    color: inherit;
    text-align: left;
    display: block;
    max-width: 100%;
  }
  .plain:hover:not(:disabled) {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
</style>
