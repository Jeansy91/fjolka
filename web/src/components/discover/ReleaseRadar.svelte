<script lang="ts">
  // Discover: new releases of artists the person listens to, of the library
  // and of monitored artists. It loads on its own after the page is up.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type RadarItem } from "../../lib/api";
  import { prefs } from "../../lib/prefs.svelte";
  import { requests } from "../../lib/requests.svelte";
  import ReleaseCard from "../requests/ReleaseCard.svelte";

  let items = $state<RadarItem[] | null>(null);
  let online = $state(true);
  let phase = $state<"loading" | "ok" | "failed" | "hidden">("loading");

  $effect(() => {
    const ctrl = new AbortController();
    requests.loadInfo();
    api
      .radar(ctrl.signal)
      .then((r) => {
        items = r.items;
        online = r.online;
        phase = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        phase = e instanceof ApiError && e.status === 404 ? "hidden" : "failed";
      });
    return () => ctrl.abort();
  });

  const full = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium" }));
  function when(d: string): string {
    const p = d.split("-").map(Number);
    if (p.length >= 3) return full.format(new Date(p[0], p[1] - 1, p[2]));
    if (p.length === 2) return new Intl.DateTimeFormat(prefs.locale, { month: "long", year: "numeric" }).format(new Date(p[0], p[1] - 1, 1));
    return d;
  }
  const reason = (it: RadarItem) =>
    it.reason === "listen" ? m.radar_reason_listen({ artist: it.artist }) : it.reason === "library" ? m.radar_reason_library({ artist: it.artist }) : m.radar_reason_monitored({ artist: it.artist });
</script>

{#if phase !== "hidden"}
  <section class="row" aria-labelledby="radar-title" aria-busy={phase === "loading"}>
    <div class="row-head">
      <h2 class="section-title" id="radar-title">{m.radar_title()}</h2>
    </div>
    {#if phase === "loading"}
      <div class="grid" aria-hidden="true">
        {#each Array(5) as _, i (i)}<div class="sk"></div>{/each}
      </div>
    {:else if phase === "failed"}
      <p class="muted">{m.radar_failed()}</p>
    {:else if items && items.length}
      <p class="muted hint">{m.radar_hint()}</p>
      <div class="grid">
        {#each items as it (it.mbid)}
          <div class="item">
            <ReleaseCard album={it} showArtist {online} onchange={(s) => (it.status = s)} />
            <span class="date" class:soon={it.upcoming}>{it.upcoming ? m.radar_upcoming({ date: when(it.firstReleaseDate) }) : m.radar_released({ date: when(it.firstReleaseDate) })}</span>
            <span class="why" title={reason(it)}>{reason(it)}</span>
          </div>
        {/each}
      </div>
    {:else}
      <div class="card empty"><p class="muted">{m.radar_empty()}</p></div>
    {/if}
  </section>
{/if}

<style>
  .row {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .row-head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
  }
  .hint {
    margin: 0;
    font-size: 13px;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 20px 16px;
  }
  .item {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .date {
    font-size: 13px;
    font-weight: 600;
  }
  .date.soon {
    color: var(--fj-muted);
  }
  .why {
    font-size: 13px;
    color: var(--fj-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sk {
    aspect-ratio: 1;
    border-radius: 16px;
    background: var(--fj-tint);
  }
  .empty {
    padding: 22px 26px;
  }
  .empty p {
    margin: 0;
  }
  @media (max-width: 720px) {
    .grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
</style>
