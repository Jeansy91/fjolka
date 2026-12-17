<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, type Album } from "../lib/api";
  import { player } from "../lib/player.svelte";
  import AlbumCard from "../components/AlbumCard.svelte";
  import Cover from "../components/Cover.svelte";
  import DiscoveryRange from "../components/DiscoveryRange.svelte";
  import EmptyLibrary from "../components/EmptyLibrary.svelte";
  import Icon from "../components/Icon.svelte";
  import UpNext from "../components/UpNext.svelte";
  import { session } from "../lib/session.svelte";

  import { discoveryRange } from "../lib/discoveryRange.svelte";
  import { toast } from "../lib/toast.svelte";

  let picks = $state<Album[]>([]);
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
      api.randomAlbums(13, ctrl.signal),
      api.albums("recent", undefined, 6, ctrl.signal),
      api.recentlyPlayedAlbums(6, ctrl.signal),
    ])
      .then(([r, n, p]) => {
        picks = r;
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

  // The first seven random albums take turns as "fresh find"; the rest fill the crate.
  const finds = $derived(picks.slice(0, Math.min(7, Math.max(1, picks.length - 6))));
  const find = $derived(finds[findIndex]);
  const crate = $derived(picks.slice(finds.length, finds.length + 6));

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
              <Cover albumId={find.id} hasCover={find.hasCover} rev={find.coverRev} size="112px" />
              <div class="fresh-meta">
                <h2 id="fresh-title"><a href={`/albums/${find.id}`}>{find.title}</a></h2>
                <div>
                  <a href={`/artists/${find.artist.id}`}>{find.artist.name}</a>{find.year ? ` · ${find.year}` : ""}
                </div>
              </div>
            </div>
            <p class="why"><b>{m.fresh_why()}</b> {m.fresh_reason()}</p>
            <div class="fresh-actions">
              <button type="button" class="btn on-block" onclick={() => playAlbum(find.id)}>{m.play()}</button>
              <button type="button" class="btn on-block-outline" onclick={() => artistRadio(find.artist.id)}>{m.artist_radio()}</button>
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
  }
</style>
