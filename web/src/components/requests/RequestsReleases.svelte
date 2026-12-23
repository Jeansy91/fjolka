<script lang="ts">
  // Tab "Neuerscheinungen": upcoming and new releases of the monitored artists.
  import { untrack } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, releaseCoverUrl, type ReleaseEvent } from "../../lib/api";
  import { ago } from "../../lib/format";
  import { PagedItems } from "../../lib/paged.svelte";
  import { prefs } from "../../lib/prefs.svelte";
  import Cover from "../library/Cover.svelte";
  import MoreRows from "../ui/MoreRows.svelte";
  import StatusChip from "../ui/StatusChip.svelte";

  let { online }: { online: boolean } = $props();

  const upcoming = new PagedItems<ReleaseEvent>((limit, cursor) => api.releases("upcoming", limit, cursor), 200);
  const recent = new PagedItems<ReleaseEvent>((limit, cursor) => api.releases("recent", limit, cursor), 200);
  $effect(() => {
    untrack(() => {
      upcoming.reset();
      recent.reset();
    });
  });

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium" }));
  // A release date may be partial ("2027" or "2027-03"): show what MusicBrainz knows.
  function releaseDate(d: string): string {
    const parts = d.split("-").map(Number);
    if (parts.length >= 3) return dateFmt.format(new Date(parts[0], parts[1] - 1, parts[2]));
    if (parts.length === 2) return new Intl.DateTimeFormat(prefs.locale, { month: "long", year: "numeric" }).format(new Date(parts[0], parts[1] - 1, 1));
    return d;
  }
</script>

<div class="panel">
  {#if upcoming.items?.length}
    <section aria-labelledby="req-upcoming">
      <h2 class="section-title" id="req-upcoming">{m.req_upcoming_title()}</h2>
      <ul class="card rows">
        {#each upcoming.items as r (r.mbid)}
          {@render release(r)}
        {/each}
      </ul>
      <MoreRows list={upcoming} />
      <p class="muted hint">{m.req_upcoming_hint()}</p>
    </section>
  {/if}

  {#if recent.items?.length}
    <section aria-labelledby="req-new">
      <h2 class="section-title" id="req-new">{m.req_new_title()}</h2>
      <ul class="card rows">
        {#each recent.items as r (r.mbid)}
          {@render release(r)}
        {/each}
      </ul>
      <MoreRows list={recent} />
      <p class="muted hint">{m.req_new_hint()}</p>
    </section>
  {/if}

  {#if upcoming.items && recent.items && !upcoming.items.length && !recent.items.length}
    <section><p class="muted">{m.req_releases_empty()}</p></section>
  {/if}
</div>

{#snippet release(r: ReleaseEvent)}
  <li class="row">
    {#if r.library}
      <a class="cover-link" href={`/albums/${r.library.id}`} tabindex="-1" aria-hidden="true">
        <Cover albumId={r.library.id} hasCover={r.library.hasCover} rev={r.library.coverRev} size="48px" radius="12px" />
      </a>
    {:else}
      <Cover albumId={r.mbid.charCodeAt(0) + r.mbid.charCodeAt(1)} hasCover={online} src={releaseCoverUrl(r.mbid)} size="48px" radius="12px" />
    {/if}
    <div class="main">
      {#if r.library}
        <a class="title" href={`/albums/${r.library.id}`}>{r.title}</a>
      {:else}
        <span class="title">{r.title}</span>
      {/if}
      <span class="meta">{[r.artist, r.primaryType, releaseDate(r.firstReleaseDate)].filter(Boolean).join(" · ")}</span>
      {#if !r.upcoming}<span class="meta small">{m.req_new_found({ when: ago(r.detectedAt, prefs.locale) })}</span>{/if}
    </div>
    <div class="side">
      {#if r.status === "library"}
        <StatusChip tone="ok" label={m.req_in_library()} />
      {:else if r.status === "wanted"}
        <StatusChip tone="info" label={r.autoWanted ? m.req_new_auto() : m.req_status_wanted()} />
      {:else if r.status === "requested"}
        <StatusChip tone="wait" label={m.req_status_requested()} />
      {:else if r.upcoming}
        <StatusChip tone="muted" label={m.req_upcoming_chip({ date: releaseDate(r.firstReleaseDate) })} />
      {/if}
    </div>
  </li>
{/snippet}
