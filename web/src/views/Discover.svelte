<script lang="ts">
  import { MediaQuery } from "svelte/reactivity";
  import { m } from "../lib/paraglide/messages.js";
  import { api, type Album, type Mix } from "../lib/api";
  import { player } from "../lib/player.svelte";
  import AlbumCard from "../components/library/AlbumCard.svelte";
  import DiscoveryRange from "../components/discover/DiscoveryRange.svelte";
  import EmptyLibrary from "../components/library/EmptyLibrary.svelte";
  import PicksCard from "../components/discover/PicksCard.svelte";
  import RadioColumn from "../components/discover/RadioColumn.svelte";
  import ReleaseRadar from "../components/discover/ReleaseRadar.svelte";
  import WeeklyDiscovery from "../components/discover/WeeklyDiscovery.svelte";
  import MixCard from "../components/discover/MixCard.svelte";
  import RowArrows from "../components/ui/RowArrows.svelte";
  import ThemesRow from "../components/discover/ThemesRow.svelte";
  import { requests } from "../lib/requests.svelte";
  import { session } from "../lib/session.svelte";

  import { discoveryRange } from "../lib/discoveryRange.svelte";
  import { toast } from "../lib/toast.svelte";
  import { fitColumns } from "../lib/tiles";
  import { RowScroll } from "../lib/rowScroll.svelte";

  // The cover rows are one line: as many as fit the measured width (two
  // columns and six covers on phones). The rest is not rendered at all.
  const FETCH = 24;
  let mainWidth = $state(0);
  let windowWidth = $state(window.innerWidth);
  const narrow = $derived(windowWidth <= 720);
  const cols = $derived(narrow ? 2 : mainWidth ? Math.max(4, fitColumns(mainWidth)) : 6);
  const shown = $derived(narrow ? 6 : cols);
  const mixScroll = new RowScroll();

  // The range card moves beside the finds when three tiles of 300px still fit.
  const BESIDE = 500 + 24 + 948;

  let picks = $state<Album[]>([]);
  let mixes = $state<Mix[] | null>(null);
  let mixesLoading = $state(false);
  let mixesFailed = $state(false);
  let playingMix = $state<number | null>(null);
  let recent = $state<Album[]>([]);
  let played = $state<Album[]>([]);
  let loaded = $state(false);
  let failed = $state(false);
  let reload = $state(0);

  $effect(() => {
    reload;
    const ctrl = new AbortController();
    Promise.all([
      api.randomAlbums(FETCH, ctrl.signal),
      api.albums("recent", undefined, FETCH, ctrl.signal),
      api.recentlyPlayedAlbums(FETCH, ctrl.signal),
    ])
      .then(([r, n, p]) => {
        picks = r;
        recent = n.items;
        played = p;
        loaded = true;
        failed = false;
      })
      .catch((e) => {
        if (e.name !== "AbortError") failed = true;
      });
    return () => ctrl.abort();
  });

  const crate = $derived(picks.slice(0, shown));

  // The radio column: on wide screens only, and not beside an error or the
  // empty library. Without stations it leaves its place to the page.
  const wide = new MediaQuery("(min-width: 1001px)");
  const radio = $derived(wide.current && !failed && !(loaded && picks.length === 0));
  let noStations = $state(false);

  // The mixes. They are made for the stored range, so a change of the range
  // (once it has reached the server) loads them again.
  $effect(() => {
    reload;
    discoveryRange.saved;
    const ctrl = new AbortController();
    mixesLoading = true;
    api
      .mixes(ctrl.signal)
      .then((r) => {
        mixes = r;
        mixesFailed = false;
        mixesLoading = false;
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        mixesFailed = true;
        mixesLoading = false;
      });
    return () => ctrl.abort();
  });
  const dailyCount = $derived(mixes?.filter((x) => x.kind === "daily").length ?? 0);
  const mixesBusy = $derived(mixesLoading || discoveryRange.pending);

  async function playMix(mix: Mix) {
    if (playingMix !== null) return;
    playingMix = mix.id;
    try {
      const d = await api.mix(mix.id);
      player.playTracks(
        d.tracks.map((t) => t.track),
        0,
        `mix:${mix.id}`,
      );
    } catch {
      toast.show(m.mix_play_failed());
    } finally {
      playingMix = null;
    }
  }

  const hour = new Date().getHours();
  const greetingWord = hour < 11 ? m.greeting_morning() : hour < 18 ? m.greeting_afternoon() : m.greeting_evening();
  const greeting = $derived(
    session.user ? m.greeting_name({ greeting: greetingWord, name: session.user.displayName }) : greetingWord,
  );
</script>

<svelte:window bind:innerWidth={windowWidth} />

<div class="page" class:with-column={radio && !noStations}>
  <div class="main" bind:clientWidth={mainWidth} style:--cols={cols}>
    {#if failed}
      <section class="card notice">
        <p>{m.load_error()}</p>
        <button type="button" class="btn btn-secondary" onclick={() => reload++}>{m.retry()}</button>
      </section>
    {:else if loaded && picks.length === 0}
      <EmptyLibrary onfinished={() => reload++} />
    {:else}
      <div class="top" class:beside={mainWidth >= BESIDE}>
        <section class="card intro">
          <div>
            <div class="muted greeting">{greeting}</div>
            <h1 class="page-title">{m.discover_title()}</h1>
          </div>
          <DiscoveryRange value={discoveryRange.value} onchange={(v) => discoveryRange.set(v)} />
        </section>

        <PicksCard />
      </div>

      <section class="row mixes" aria-labelledby="mixes-title" aria-busy={mixesBusy}>
        <div class="row-head">
          <h2 class="section-title" id="mixes-title">{m.mixes_title()}</h2>
          <span class="muted updating" class:on={mixesBusy && mixes !== null} role="status">{mixesBusy && mixes !== null ? m.mix_loading() : ""}</span>
          <RowArrows scroll={mixScroll} />
        </div>
        {#if mixesFailed && mixes === null}
          <p class="muted">{m.mixes_failed()}</p>
        {:else if mixes === null}
          <div class="mix-row" aria-hidden="true">
            {#each Array(4) as _, i (i)}<div class="mix-skeleton"></div>{/each}
          </div>
        {:else if mixes.length === 0}
          <div class="card mix-empty">
            <h3>{m.mixes_empty_title()}</h3>
            <p class="muted">{m.mixes_empty_body()}</p>
          </div>
        {:else}
          <div class="mix-row fade-row bleeds" class:busy={mixesBusy} {@attach mixScroll.attach}>
            {#each mixes as mix (mix.id)}
              <MixCard {mix} busy={playingMix !== null} onplay={() => playMix(mix)} />
            {/each}
          </div>
          {#if dailyCount < 3}<p class="muted hint">{m.mixes_few_hint()}</p>{/if}
        {/if}
      </section>

      <ThemesRow />

      {#if requests.usable}
        <ReleaseRadar />

        <WeeklyDiscovery />
      {/if}

      {#if crate.length}
        <section class="row">
          <div class="row-head">
            <h2 class="section-title">{m.crate_title()}</h2>
          </div>
          <div class="covers">
            {#each crate as album (album.id)}
              <AlbumCard {album} />
            {/each}
          </div>
        </section>
      {/if}

      {#if played.length}
        <section class="row">
          <div class="row-head">
            <h2 class="section-title">{m.recently_played()}</h2>
            <a class="muted see-all" href="/library/history">{m.see_all()}</a>
          </div>
          <div class="covers">
            {#each played.slice(0, shown) as album (album.id)}
              <AlbumCard {album} />
            {/each}
          </div>
        </section>
      {/if}

      {#if recent.length}
        <section class="row">
          <div class="row-head">
            <h2 class="section-title">{m.recently_added()}</h2>
            <a class="muted see-all" href="/library?sort=recent">{m.see_all()}</a>
          </div>
          <div class="covers">
            {#each recent.slice(0, shown) as album (album.id)}
              <AlbumCard {album} />
            {/each}
          </div>
        </section>
      {/if}
    {/if}
  </div>

  {#if radio}
    <RadioColumn bind:empty={noStations} />
  {/if}
</div>

<style>
  .with-column {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 320px;
    gap: 24px;
    align-items: start;
  }
  .main {
    display: flex;
    flex-direction: column;
    gap: 32px;
    min-width: 0;
  }
  .top {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 24px;
  }
  .intro {
    padding: 28px 32px;
    display: flex;
    flex-direction: column;
    gap: 22px;
  }
  .greeting {
    font-size: 15px;
    margin-bottom: 4px;
  }
  .hint {
    margin: 0;
    font-size: 13px;
  }
  .row {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .row-head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  .see-all {
    font-size: 15px;
    font-weight: 500;
  }
  .see-all:hover {
    color: var(--fj-text);
  }
  .covers {
    display: grid;
    grid-template-columns: repeat(var(--cols), minmax(0, 1fr));
    gap: 16px;
  }
  .mix-row {
    display: flex;
    gap: 16px;
    overflow-x: auto;
    scroll-snap-type: x proximity;
    /* Room for focus rings, and a little air above the scrollbar. */
    padding: 5px 5px 10px;
    margin: -5px;
    scroll-padding-inline: var(--fj-fade-width);
    transition:
      opacity 0.2s,
      --fj-fade-start 0.2s,
      --fj-fade-end 0.2s;
  }
  .mix-row > :global(*) {
    flex: 0 0 188px;
    scroll-snap-align: start;
  }
  .mix-row.busy {
    opacity: 0.55;
  }
  .mix-skeleton {
    height: 296px;
    border-radius: 26px;
    background: var(--fj-track);
  }
  .mix-empty {
    padding: 24px 28px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .mix-empty h3 {
    font-size: 18px;
  }
  .mix-empty p {
    margin: 0;
  }
  .mixes .row-head {
    justify-content: flex-start;
    gap: 12px;
  }
  .updating {
    margin-left: auto;
    font-size: 13px;
    min-height: 1.2em;
    opacity: 0;
    transition: opacity 0.2s;
  }
  .updating.on {
    opacity: 1;
  }
  .notice {
    padding: 28px 32px;
    display: flex;
    align-items: center;
    gap: 16px;
    justify-content: space-between;
  }
  .notice p {
    margin: 0;
  }

  /* Without any picks the range card has the line to itself. */
  .intro:only-child {
    grid-column: 1 / -1;
  }
  /* Beside the finds the range card stays small; any height to spare goes
     between its parts. */
  .top.beside {
    grid-template-columns: 500px minmax(0, 1fr);
  }
  .beside .intro {
    padding: 22px 26px;
    gap: 14px;
    justify-content: space-between;
  }
  .beside .intro .page-title {
    font-size: 28px;
  }
  @media (max-width: 720px) {
    .intro {
      padding: 22px 18px;
    }
    .mix-row {
      gap: 12px;
      margin-inline: calc(-1 * var(--fj-gutter));
      padding-inline: var(--fj-gutter);
      scroll-padding-inline: var(--fj-gutter);
    }
    .mix-row > :global(*) {
      flex-basis: 168px;
    }
    .mix-skeleton {
      height: 258px;
    }
  }
</style>
