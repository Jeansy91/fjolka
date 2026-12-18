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
  import ThemesRow from "../components/ThemesRow.svelte";
  import UpNext from "../components/UpNext.svelte";
  import { session } from "../lib/session.svelte";

  import { discoveryRange } from "../lib/discoveryRange.svelte";
  import { toast } from "../lib/toast.svelte";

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
      api.randomAlbums(6, ctrl.signal),
      api.freshAlbums(7, ctrl.signal),
      api.albums("recent", undefined, 6, ctrl.signal),
      api.recentlyPlayedAlbums(6, ctrl.signal),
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
  // "fresh find"; without history they are random albums.
  const find = $derived(finds[findIndex]);
  const crate = $derived(picks.slice(0, 6));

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

<div class="page discover">
  <div class="main">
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

        <section class="fresh" aria-labelledby="fresh-title">
          <div class="fresh-head">
            <span>{m.fresh_find()}</span>
            {#if finds.length > 1}<span class="num">{findIndex + 1} / {finds.length}</span>{/if}
          </div>
          {#if find}
            <div class="fresh-album">
              <Cover albumId={find.album.id} hasCover={find.album.hasCover} rev={find.album.coverRev} size="112px" />
              <div class="fresh-meta">
                <h2 id="fresh-title"><a href={`/albums/${find.album.id}`}>{find.album.title}</a></h2>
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
              {#if finds.length > 1}
                <button
                  type="button"
                  class="next-find"
                  aria-label={m.next_find()}
                  onclick={() => (findIndex = (findIndex + 1) % finds.length)}
                >
                  <Icon name="arrow" />
                </button>
              {/if}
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
          <div class="mix-row" class:busy={mixesBusy}>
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
            {#each played as album (album.id)}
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
            {#each recent as album (album.id)}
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
    grid-template-columns: minmax(0, 1fr) minmax(0, 420px);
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
    justify-content: space-between;
    font-size: 14px;
    font-weight: 600;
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
  .fresh-meta h2 {
    font-size: 28px;
    line-height: 1.05;
    letter-spacing: -0.02em;
    margin-bottom: 4px;
    overflow-wrap: anywhere;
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
    margin-top: auto;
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
    margin-left: auto;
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
    grid-template-columns: repeat(6, minmax(0, 1fr));
    gap: 16px;
  }
  .mix-row {
    display: flex;
    gap: 16px;
    overflow-x: auto;
    scroll-snap-type: x proximity;
    padding: 2px 2px 10px;
    margin: -2px;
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
  .updating {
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

  @media (max-width: 1280px) {
    .top {
      grid-template-columns: 1fr;
    }
    .covers {
      grid-template-columns: repeat(4, minmax(0, 1fr));
    }
    .covers > :global(:nth-child(n + 5)) {
      display: none;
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
    .covers {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
    .covers > :global(:nth-child(n + 5)) {
      display: flex;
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
