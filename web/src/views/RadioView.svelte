<script lang="ts">
  // The radio page: pick how adventurous radios should be, then start one
  // from an artist you play, like or might love.
  import { m } from "../lib/paraglide/messages.js";
  import { api, type RadioStation, type RadioStations } from "../lib/api";
  import { player } from "../lib/player.svelte";
  import { discoveryRange } from "../lib/discoveryRange.svelte";
  import { toast } from "../lib/toast.svelte";
  import ArtistAvatar from "../components/library/ArtistAvatar.svelte";
  import DiscoveryRange from "../components/discover/DiscoveryRange.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import LoadMore from "../components/ui/LoadMore.svelte";

  let stations = $state<RadioStations | null>(null);
  let failed = $state(false);
  let reload = $state(0);
  let starting = $state<number | null>(null);

  // Further liked artists, loaded while scrolling.
  const PAGE = 24;
  let likedExtra = $state<RadioStation[]>([]);
  let likedMore = $state(false);
  let likedLoading = false;
  let likedFailed = $state(false);

  $effect(() => {
    reload;
    const ctrl = new AbortController();
    api
      .radioStations(ctrl.signal)
      .then((s) => {
        stations = s;
        likedExtra = [];
        likedMore = s.likedMore;
        likedFailed = false;
        failed = false;
      })
      .catch((e) => {
        if (e.name !== "AbortError") failed = true;
      });
    return () => ctrl.abort();
  });

  async function loadMoreLiked() {
    if (!stations || !likedMore || likedLoading || likedFailed) return;
    likedLoading = true;
    const base = stations;
    try {
      const r = await api.radioLikedStations(base.liked.length + likedExtra.length, PAGE);
      if (stations !== base) return;
      const have = new Set([...base.liked, ...likedExtra].map((s) => s.artist.id));
      likedExtra = [...likedExtra, ...r.items.filter((s) => !have.has(s.artist.id))];
      likedMore = r.more && r.items.length > 0;
    } catch {
      likedFailed = true;
    } finally {
      likedLoading = false;
    }
  }

  const sections = $derived(
    stations
      ? [
          { key: "top", title: m.radio_section_top(), items: stations.top },
          { key: "fresh", title: m.radio_section_fresh(), items: stations.fresh },
          { key: "liked", title: m.radio_section_liked(), items: [...stations.liked, ...likedExtra] },
        ].filter((s) => s.items.length > 0)
      : [],
  );

  function why(s: RadioStation): string {
    const r = s.reason;
    if (r.code === "top_artist") return m.radio_top_reason({ count: String(r.playCount ?? 0) });
    if (r.code === "liked_song") return m.radio_liked_reason({ title: r.trackTitle ?? "" });
    return m.radio_fresh_reason({ artist: r.artistName ?? "" });
  }

  async function start(s: RadioStation) {
    if (starting !== null) return;
    starting = s.artist.id;
    try {
      if (!(await player.startRadio("artist", s.artist.id))) toast.show(m.radio_nothing());
    } catch {
      toast.show(m.radio_failed());
    } finally {
      starting = null;
    }
  }

  const active = (s: RadioStation) => player.radio?.kind === "artist" && player.radio.id === s.artist.id;
</script>

<div class="page">
  <header class="head">
    <h1 class="page-title">{m.radio_title()}</h1>
    <p class="muted lead">{m.radio_lead()}</p>
  </header>

  <section class="card range-card">
    <DiscoveryRange value={discoveryRange.value} onchange={(v) => discoveryRange.set(v)} />
    <p class="hint muted">{m.range_hint()}</p>
  </section>

  {#if failed}
    <section class="card notice">
      <p>{m.load_error()}</p>
      <button type="button" class="btn btn-secondary" onclick={() => reload++}>{m.retry()}</button>
    </section>
  {:else if !stations}
    <div class="grid" aria-busy="true">
      {#each Array(6) as _, i (i)}
        <div class="skeleton" aria-hidden="true"></div>
      {/each}
    </div>
  {:else if sections.length === 0}
    <section class="card empty">
      <span class="empty-icon" aria-hidden="true"><Icon name="radio" size={28} /></span>
      <h2>{m.radio_empty_title()}</h2>
      <p class="muted">{m.radio_empty_body()}</p>
      <p class="muted">{m.radio_empty_hint()}</p>
      <a class="btn btn-secondary" href="/library/artists">{m.radio_browse_artists()}</a>
    </section>
  {:else}
    {#each sections as section (section.key)}
      <section aria-labelledby={`radio-${section.key}`}>
        <h2 class="section-title" id={`radio-${section.key}`}>{section.title}</h2>
        <ul class="grid">
          {#each section.items as s (s.artist.id)}
            <li class="tile" class:active={active(s)}>
              <button
                type="button"
                class="face"
                aria-label={m.radio_start_artist({ name: s.artist.name })}
                aria-busy={starting === s.artist.id}
                disabled={starting !== null}
                onclick={() => start(s)}
              >
                <ArtistAvatar artist={s.artist} size="100%" sizes="180px" />
                <span class="play" aria-hidden="true"><Icon name="play" size={22} /></span>
                {#if active(s)}<span class="live">{m.radio_playing()}</span>{/if}
              </button>
              <a class="name" href={`/artists/${s.artist.id}`}>{s.artist.name}</a>
              <span class="why muted">{why(s)}</span>
            </li>
          {/each}
        </ul>
        {#if section.key === "liked" && likedMore}
          {#if likedFailed}
            <div class="more">
              <button
                type="button"
                class="btn btn-secondary"
                onclick={() => {
                  likedFailed = false;
                  loadMoreLiked();
                }}>{m.retry()}</button
              >
            </div>
          {:else}
            <LoadMore onvisible={loadMoreLiked} />
          {/if}
        {/if}
      </section>
    {/each}
  {/if}
</div>

<style>
  .page {
    display: flex;
    flex-direction: column;
    gap: 32px;
  }
  .head {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .lead {
    margin: 0;
    font-size: 16px;
  }
  .range-card {
    padding: 24px 32px;
    max-width: 860px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .hint {
    margin: 0;
    font-size: 13px;
  }
  .section-title {
    margin-bottom: 16px;
  }
  .grid {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 28px 20px;
  }
  .more {
    display: flex;
    justify-content: center;
    margin-top: 20px;
  }
  .tile {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
    min-width: 0;
    text-align: center;
  }
  .face {
    position: relative;
    display: block;
    width: 100%;
    max-width: 180px;
    aspect-ratio: 1;
    padding: 0;
    margin-bottom: 8px;
    border: 0;
    border-radius: 50%;
    background: transparent;
    cursor: pointer;
  }
  .face:disabled {
    cursor: progress;
  }
  .face[aria-busy="true"] {
    opacity: 0.6;
  }
  .play {
    position: absolute;
    right: 4px;
    bottom: 4px;
    width: 48px;
    height: 48px;
    border-radius: 24px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    display: flex;
    align-items: center;
    justify-content: center;
    box-shadow: 0 8px 20px -8px rgb(0 0 0 / 0.5);
    transition: transform 0.15s;
  }
  .face:hover .play,
  .face:focus-visible .play {
    transform: scale(1.08);
  }
  .face:focus-visible {
    outline: 3px solid var(--fj-text);
    outline-offset: 3px;
  }
  .tile.active .face {
    box-shadow: 0 0 0 4px var(--fj-block);
  }
  .live {
    position: absolute;
    left: 50%;
    top: 8px;
    transform: translateX(-50%);
    padding: 2px 10px;
    border-radius: 12px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    font-size: 12px;
    font-weight: 700;
  }
  .name {
    max-width: 100%;
    font-size: 16px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .name:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .why {
    max-width: 100%;
    font-size: 13px;
    line-height: 1.3;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
  }
  .skeleton {
    aspect-ratio: 1;
    max-width: 180px;
    border-radius: 50%;
    background: var(--fj-track);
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
  .empty {
    padding: 40px;
    max-width: 640px;
    display: flex;
    flex-direction: column;
    gap: 12px;
    align-items: flex-start;
  }
  .empty h2 {
    font-size: 24px;
    letter-spacing: -0.02em;
  }
  .empty p {
    margin: 0;
  }
  .empty-icon {
    width: 56px;
    height: 56px;
    border-radius: 28px;
    background: var(--fj-tint);
    color: var(--fj-text);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  @media (max-width: 720px) {
    .page {
      gap: 24px;
    }
    .range-card {
      padding: 20px 16px;
    }
    /* Three small tiles per row on a phone, names below. */
    .grid {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 20px 10px;
    }
    .face {
      max-width: 112px;
      margin-bottom: 4px;
    }
    .play {
      right: 0;
      bottom: 0;
      width: 36px;
      height: 36px;
      border-radius: 18px;
    }
    .name {
      font-size: 14px;
    }
    .why {
      font-size: 12px;
    }
    .empty {
      padding: 28px 20px;
    }
  }
</style>
