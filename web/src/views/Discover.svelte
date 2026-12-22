<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, type Album, type FreshAlbum, type Mix } from "../lib/api";
  import { player } from "../lib/player.svelte";
  import AlbumCard from "../components/AlbumCard.svelte";
  import Cover from "../components/Cover.svelte";
  import DiscoveryRange from "../components/DiscoveryRange.svelte";
  import EmptyLibrary from "../components/EmptyLibrary.svelte";
  import Icon from "../components/Icon.svelte";
  import ReleaseRadar from "../components/ReleaseRadar.svelte";
  import WeeklyDiscovery from "../components/WeeklyDiscovery.svelte";
  import MixCard from "../components/MixCard.svelte";
  import RowArrows from "../components/RowArrows.svelte";
  import ThemesRow from "../components/ThemesRow.svelte";
  import UpNext from "../components/UpNext.svelte";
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

  let picks = $state<Album[]>([]);
  let finds = $state<FreshAlbum[]>([]);
  let mixes = $state<Mix[] | null>(null);
  let mixesLoading = $state(false);
  let mixesFailed = $state(false);
  let playingMix = $state<number | null>(null);
  let recent = $state<Album[]>([]);
  let played = $state<Album[]>([]);
  let findIndex = $state(0);
  let loaded = $state(false);
  let failed = $state(false);
  let reload = $state(0);

  $effect(() => {
    reload;
    const ctrl = new AbortController();
    Promise.all([
      api.randomAlbums(FETCH, ctrl.signal),
      api.freshAlbums(7, ctrl.signal),
      api.albums("recent", undefined, FETCH, ctrl.signal),
      api.recentlyPlayedAlbums(FETCH, ctrl.signal),
    ])
      .then(([r, f, n, p]) => {
        picks = r;
        finds = f;
        recent = n.items;
        played = p;
        findIndex = 0;
        loaded = true;
        failed = false;
      })
      .catch((e) => {
        if (e.name !== "AbortError") failed = true;
      });
    return () => ctrl.abort();
  });

  // Albums by artists you never played that fit your taste take turns as
  // "fresh find"; without history they are random albums. The card shows as
  // many side by side as it has room for, up to three.
  const FIND_MIN = 380;
  const FIND_GAP = 32;
  let freshWidth = $state(0);
  // clientWidth includes the padding of the card.
  const findCols = $derived(Math.min(3, Math.max(1, fitColumns(freshWidth - (narrow ? 48 : 52), FIND_MIN, FIND_GAP))));
  const findCount = $derived(Math.min(findCols, finds.length));
  const shownFinds = $derived(Array.from({ length: findCount }, (_, i) => finds[(findIndex + i) % finds.length]));
  // The two-column head (see the media query for .top).
  const wide = $derived(windowWidth > 1280);
  const crate = $derived(picks.slice(0, shown));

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

  async function artistRadio(id: number) {
    try {
      if (!(await player.startRadio("artist", id))) toast.show(m.radio_nothing());
    } catch {
      toast.show(m.radio_failed());
    }
  }

  async function playAlbum(id: number) {
    const album = await api.album(id);
    player.playTracks(album.tracks, 0, `album:${id}`);
  }
</script>

<svelte:window bind:innerWidth={windowWidth} />

<div class="page discover">
  <div class="main" bind:clientWidth={mainWidth} style:--cols={cols}>
    {#if failed}
      <section class="card notice">
        <p>{m.load_error()}</p>
        <button type="button" class="btn btn-secondary" onclick={() => reload++}>{m.retry()}</button>
      </section>
    {:else if loaded && picks.length === 0}
      <EmptyLibrary onfinished={() => reload++} />
    {:else}
      <div class="top">
        <section class="card intro">
          <div>
            <div class="muted greeting">{greeting}</div>
            <h1 class="page-title">{m.discover_title()}</h1>
          </div>
          <DiscoveryRange value={discoveryRange.value} onchange={(v) => discoveryRange.set(v)} />
          <p class="hint muted">{m.range_hint()}</p>
        </section>

        <section class="fresh" aria-labelledby="fresh-title" bind:clientWidth={freshWidth}>
          <div class="fresh-head">
            <h2 id="fresh-title">{m.fresh_find()}</h2>
            {#if finds.length > findCount}
              <span class="num">{findIndex + 1}{findCount > 1 ? `–${((findIndex + findCount - 1) % finds.length) + 1}` : ""} / {finds.length}</span>
              <button
                type="button"
                class="next-find"
                aria-label={m.next_find()}
                onclick={() => (findIndex = (findIndex + findCount) % finds.length)}
              >
                <Icon name="arrow" />
              </button>
            {/if}
          </div>
          {#if shownFinds.length}
            <div class="finds" style:--finds={findCount}>
              {#each shownFinds as find (find.album.id)}
                <div class="find">
                  <div class="fresh-album">
                    <Cover albumId={find.album.id} hasCover={find.album.hasCover} rev={find.album.coverRev} size={wide ? "96px" : "112px"} />
                    <div class="fresh-meta">
                      <h3><a href={`/albums/${find.album.id}`}>{find.album.title}</a></h3>
                      <div>
                        <a href={`/artists/${find.album.artist.id}`}>{find.album.artist.name}</a>{find.album.year ? ` · ${find.album.year}` : ""}
                      </div>
                    </div>
                  </div>
                  <p class="why">
                    <b>{m.fresh_why()}</b>
                    {find.reason ? m.fresh_reason_similar({ artist: find.reason.artistName ?? "" }) : m.fresh_reason()}
                  </p>
                  <div class="fresh-actions">
                    <button type="button" class="btn on-block" onclick={() => playAlbum(find.album.id)}>{m.play()}</button>
                    <button type="button" class="btn on-block-outline" onclick={() => artistRadio(find.album.artist.id)}>{m.artist_radio()}</button>
                  </div>
                </div>
              {/each}
            </div>
          {:else}
            <div class="fresh-album skeleton" aria-hidden="true"></div>
          {/if}
        </section>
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
          <div class="mix-row" class:busy={mixesBusy} {@attach mixScroll.attach}>
            {#each mixes as mix (mix.id)}
              <MixCard {mix} busy={playingMix !== null} onplay={() => playMix(mix)} />
            {/each}
          </div>
          {#if dailyCount < 3}<p class="muted hint">{m.mixes_few_hint()}</p>{/if}
        {/if}
      </section>

      <ThemesRow />

      <ReleaseRadar />

      <WeeklyDiscovery />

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

  <UpNext />
</div>

<style>
  .discover {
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
    grid-template-columns: 500px minmax(0, 1fr);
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
  .fresh {
    background: var(--fj-block);
    color: var(--fj-on-block);
    border-radius: 24px;
    padding: 24px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .fresh-head {
    display: flex;
    align-items: center;
    gap: 12px;
    /* As high as the arrow, so it is the same with and without one. */
    min-height: 44px;
    margin-block: -10px;
    font-size: 14px;
    font-weight: 600;
  }
  .fresh-head h2 {
    margin-right: auto;
    font-size: inherit;
    font-weight: inherit;
    letter-spacing: normal;
  }
  .finds {
    flex: 1;
    display: grid;
    grid-template-columns: repeat(var(--finds), minmax(0, 1fr));
    grid-template-rows: auto 1fr auto;
    column-gap: 32px;
  }
  /* The columns share their rows, so a long title moves all of them alike. */
  .find {
    display: grid;
    grid-row: span 3;
    grid-template-rows: subgrid;
    row-gap: 16px;
    min-width: 0;
  }
  .fresh-album {
    display: flex;
    gap: 18px;
    align-items: center;
    min-width: 0;
  }
  .fresh-album.skeleton {
    height: 112px;
  }
  .fresh-meta {
    min-width: 0;
    font-size: 15px;
  }
  .fresh-meta h3 {
    font-size: 26px;
    line-height: 1.1;
    letter-spacing: -0.02em;
    margin-bottom: 4px;
    overflow-wrap: anywhere;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    overflow: hidden;
  }
  /* Inside the clamp an outer ring would be cut off. */
  .fresh-meta h3 a:focus-visible {
    outline-offset: -3px;
  }
  .fresh a:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .why {
    margin: 0;
    font-size: 15px;
    line-height: 1.45;
  }
  .fresh-actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .on-block {
    background: var(--fj-on-block);
    color: var(--fj-block);
  }
  .on-block-outline {
    background: transparent;
    border: 2px solid var(--fj-on-block);
    color: var(--fj-on-block);
  }
  .next-find {
    width: 44px;
    height: 44px;
    border-radius: 22px;
    border: 2px solid var(--fj-on-block);
    background: transparent;
    color: var(--fj-on-block);
    display: flex;
    align-items: center;
    justify-content: center;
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
    scroll-padding-inline: 5px;
    transition: opacity 0.2s;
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

  /* Beside the finds the range card stays small; any height to spare goes
     between its parts. */
  @media (min-width: 1281px) {
    .intro {
      padding: 22px 26px;
      gap: 14px;
      justify-content: space-between;
    }
    .intro .page-title {
      font-size: 28px;
    }
    .fresh {
      padding: 22px 26px;
      gap: 14px;
    }
    .find {
      row-gap: 14px;
    }
  }
  @media (max-width: 1280px) {
    .top {
      grid-template-columns: 1fr;
    }
  }
  @media (max-width: 1000px) {
    .discover {
      grid-template-columns: 1fr;
    }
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
