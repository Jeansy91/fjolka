<script lang="ts">
  // Upcoming or new releases of the monitored artists.
  import { m } from "../../lib/paraglide/messages.js";
  import { releaseCoverUrl } from "../../lib/api";
  import { ago } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";
  import { OVERVIEW_LIMIT } from "../../lib/requestsPage";
  import Cover from "../library/Cover.svelte";
  import MoreRows from "../ui/MoreRows.svelte";
  import StatusChip from "../ui/StatusChip.svelte";
  import type { Board } from "./board.svelte";
  import RequestGroup from "./RequestGroup.svelte";

  let { board, group, overview, online }: { board: Board; group: "upcoming" | "new"; overview: boolean; online: boolean } = $props();

  const list = $derived(group === "upcoming" ? board.upcoming : board.recent);
  const title = $derived(group === "upcoming" ? m.req_upcoming_title() : m.req_new_title());

  // A release date may be partial ("2027" or "2027-03"): show what MusicBrainz
  // knows. The year is left out within this one.
  function releaseDate(d: string): string {
    const [year, month, day] = d.split("-").map(Number);
    if (!month) return d;
    return new Intl.DateTimeFormat(prefs.locale, {
      day: day ? "numeric" : undefined,
      month: "long",
      year: day && year === new Date().getFullYear() ? undefined : "numeric",
    }).format(new Date(year, month - 1, day || 1));
  }
</script>

<RequestGroup {group} {title} count={list.total} {overview}>
  {#if list.items?.length}
    <ul class="card rows">
      {#each list.items.slice(0, overview ? OVERVIEW_LIMIT : undefined) as r (r.mbid)}
        {@const dated = r.upcoming && r.status === "none"}
        <li class="row" class:short={dated}>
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
            <span class="meta">{[r.artist, r.primaryType, dated ? "" : releaseDate(r.firstReleaseDate)].filter(Boolean).join(" · ")}</span>
            {#if !r.upcoming}<span class="meta small">{m.req_new_found({ when: ago(r.detectedAt, prefs.locale) })}</span>{/if}
          </div>
          {#if r.status !== "none" || dated}
            <div class="side">
              {#if r.status === "library"}
                <StatusChip tone="ok" label={m.req_in_library()} />
              {:else if r.status === "wanted"}
                <StatusChip tone="info" label={r.autoWanted ? m.req_new_auto() : m.req_status_wanted()} />
              {:else if r.status === "requested"}
                <StatusChip tone="wait" label={m.req_status_requested()} />
              {:else}
                <StatusChip tone="neutral" label={releaseDate(r.firstReleaseDate)} />
              {/if}
            </div>
          {/if}
        </li>
      {/each}
    </ul>
  {:else if list.items}
    <p class="muted">{group === "upcoming" ? m.req_empty_upcoming() : m.req_empty_new()}</p>
  {/if}
  {#if !overview || list.failed}<MoreRows {list} />{/if}
  {#if !overview && list.items?.length}<p class="muted hint">{group === "upcoming" ? m.req_upcoming_hint() : m.req_new_hint()}</p>{/if}
</RequestGroup>
