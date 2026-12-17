<script lang="ts">
  // Discover: albums by artists that are not in the library, picked every
  // week from the similarity graph. Wishing goes through the normal request flow.
  import { m } from "../lib/paraglide/messages.js";
  import { api, ApiError, type WeeklyList } from "../lib/api";
  import { requests } from "../lib/requests.svelte";
  import ReleaseCard from "./ReleaseCard.svelte";

  let data = $state<WeeklyList | null>(null);
  let phase = $state<"loading" | "ok" | "failed" | "hidden">("loading");
  const online = $derived(requests.info?.online ?? true);

  function load(signal?: AbortSignal) {
    api
      .weekly(signal)
      .then((r) => {
        data = r;
        phase = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        phase = e instanceof ApiError && e.status === 404 ? "hidden" : "failed";
      });
  }

  $effect(() => {
    const ctrl = new AbortController();
    requests.loadInfo();
    load(ctrl.signal);
    return () => ctrl.abort();
  });

  // The list of a new week is made in the background; look again once.
  $effect(() => {
    if (!data?.pending) return;
    const timer = setTimeout(() => load(), 20000);
    return () => clearTimeout(timer);
  });
</script>

{#if phase !== "hidden"}
  <section class="row" aria-labelledby="weekly-title" aria-busy={phase === "loading"}>
    <div class="row-head">
      <h2 class="section-title" id="weekly-title">{m.weekly_title()}</h2>
    </div>
    {#if phase === "loading"}
      <div class="grid" aria-hidden="true">
        {#each Array(5) as _, i (i)}<div class="sk"></div>{/each}
      </div>
    {:else if phase === "failed"}
      <p class="muted">{m.weekly_failed()}</p>
    {:else if data}
      {#if data.items.length}
        <p class="muted hint">{m.weekly_hint()}</p>
        {#if data.pending}<p class="muted hint" role="status">{m.weekly_pending()}</p>{/if}
        <div class="grid">
          {#each data.items as it (it.mbid)}
            <div class="item">
              <ReleaseCard album={it} showArtist {online} onchange={(s) => (it.status = s)} />
              <span class="why" title={m.weekly_via({ name: it.via })}>{m.weekly_via({ name: it.via })}</span>
              {#if it.artistMbid}
                <a class="disco" href={`/requests/artist/${it.artistMbid}`} aria-label={m.weekly_discography({ name: it.artist })}>{m.req_open_discography()}</a>
              {/if}
            </div>
          {/each}
        </div>
      {:else}
        <div class="card empty">
          <p class="muted" role={data.pending ? "status" : undefined}>{data.pending ? m.weekly_pending() : m.weekly_empty()}</p>
        </div>
      {/if}
    {/if}
  </section>
{/if}

<style>
  .row {
    display: flex;
    flex-direction: column;
    gap: 14px;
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
  .why {
    font-size: 13px;
    color: var(--fj-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .disco {
    font-size: 13px;
    font-weight: 600;
    min-height: 32px;
    display: inline-flex;
    align-items: center;
  }
  .disco:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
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
