<script lang="ts">
  // Discover: a mix of finds side by side, each place another kind: an album
  // by an artist never played, one not heard for a long time, and one that is
  // not in the library.
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, releaseCoverUrl, type Album, type FreshAlbum, type RediscoveredAlbum, type WeeklyItem } from "../lib/api";
  import { ago } from "../lib/format";
  import { player } from "../lib/player.svelte";
  import { prefs } from "../lib/prefs.svelte";
  import { requests } from "../lib/requests.svelte";
  import { session } from "../lib/session.svelte";
  import { fitColumns } from "../lib/tiles";
  import { toast } from "../lib/toast.svelte";
  import { weekly } from "../lib/weekly.svelte";
  import Cover from "./Cover.svelte";
  import Icon from "./Icon.svelte";

  type Pick =
    | { kind: "fresh"; key: string; album: Album; reason: FreshAlbum["reason"] }
    | { kind: "rediscover"; key: string; album: Album; found: RediscoveredAlbum }
    | { kind: "outside"; key: string; item: WeeklyItem };

  const MAX = 9;
  // A slow weekly list is left out rather than holding up the card.
  const WEEKLY_WAIT = 2500;

  let picks = $state.raw<Pick[] | null>(null);
  let index = $state(0);

  // Takes one of each kind in turn, and each album once. The random finds come
  // after the ones with a reason, but still take the place of their kind.
  function mix(fresh: FreshAlbum[], old: RediscoveredAlbum[], outside: WeeklyItem[]): Pick[] {
    const queues: Pick[][] = [
      [...fresh.filter((f) => f.reason), ...fresh.filter((f) => !f.reason)].map((f) => ({
        kind: "fresh",
        key: `album:${f.album.id}`,
        album: f.album,
        reason: f.reason,
      })),
      old.map((o) => ({ kind: "rediscover", key: `album:${o.album.id}`, album: o.album, found: o })),
      outside.map((item) => ({ kind: "outside", key: `mbid:${item.mbid}`, item })),
    ];
    const out: Pick[] = [];
    const seen = new Set<string>();
    const take = (queue: Pick[]) => {
      let p = queue.shift();
      while (p && seen.has(p.key)) p = queue.shift();
      if (p && out.length < MAX) {
        seen.add(p.key);
        out.push(p);
      }
    };
    while (out.length < MAX && queues.some((q) => q.length)) queues.forEach(take);
    return out;
  }

  // Everything is waited for before the card fills, so it does not jump.
  $effect(() => {
    const ctrl = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const wished = untrack(() => weekly.load());
    Promise.all([
      api.freshAlbums(7, ctrl.signal).catch(() => []),
      api.rediscoverAlbums(5, ctrl.signal).catch(() => []),
      Promise.race([wished, new Promise<void>((done) => (timer = setTimeout(done, WEEKLY_WAIT)))]),
    ]).then(([fresh, old]) => {
      clearTimeout(timer);
      if (ctrl.signal.aborted) return;
      const canWish = weekly.phase === "ok" && (requests.info?.online ?? true);
      const outside = canWish ? (weekly.data?.items.filter((i) => i.status === "none") ?? []) : [];
      picks = mix(fresh, old, outside);
      index = 0;
    });
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  });

  // As many side by side as the card has room for, up to three.
  const MIN = 310;
  const GAP = 32;
  let width = $state(0);
  let navWidth = $state(0);
  let windowWidth = $state(window.innerWidth);
  // clientWidth includes the padding of the card.
  const cols = $derived(Math.min(3, Math.max(1, fitColumns(width - (windowWidth <= 720 ? 48 : 52), MIN, GAP))));
  const total = $derived(picks?.length ?? 0);
  const count = $derived(Math.min(cols, total));
  const shown = $derived(Array.from({ length: count }, (_, i) => picks![(index + i) % total]));
  const paged = $derived(total > count);
  // The two-column head of Discover (see its media query for .top).
  const wide = $derived(windowWidth > 1280);
  const coverSize = $derived(wide ? "96px" : "112px");

  const kinds = {
    fresh: { icon: "sparkle", label: m.fresh_find },
    rediscover: { icon: "restore", label: m.pick_rediscover },
    outside: { icon: "external", label: m.pick_outside },
  } as const;

  function rediscoverReason(r: RediscoveredAlbum): string {
    if (r.lastPlayedAt && r.plays > 0) {
      return m.rediscover_played({ count: String(r.plays), when: ago(r.lastPlayedAt, prefs.locale, Date.now(), true) });
    }
    const count = String(r.likedSongs);
    if (r.lastPlayedAt) {
      return r.likedSongs === 1 ? m.rediscover_liked_long_one() : m.rediscover_liked_long_other({ count });
    }
    return r.likedSongs === 1 ? m.rediscover_liked_never_one() : m.rediscover_liked_never_other({ count });
  }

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

  let wishing = $state<string | null>(null);

  async function wish(item: WeeklyItem) {
    if (wishing) return;
    wishing = item.mbid;
    const req = await requests.submit("album", item.mbid, item.title);
    wishing = null;
    if (req) weekly.setStatus(item, req.status === "approved" ? "wanted" : "requested");
  }

  // Picks the placeholder of the cover. The fifth one has the colour of this
  // card and would leave only its shape.
  const seed = (mbid: string) => [...mbid].reduce((n, c) => (n * 31 + c.charCodeAt(0)) % 1000003, 7) % 4;
</script>

<svelte:window bind:innerWidth={windowWidth} />

{#if picks === null || picks.length}
  <section class="fresh" aria-labelledby="picks-title" bind:clientWidth={width}>
    <h2 class="visually-hidden" id="picks-title">{m.picks_title()}</h2>
    {#if paged}
      <div class="nav" bind:offsetWidth={navWidth}>
        <span class="num">{index + 1}{count > 1 ? `–${((index + count - 1) % total) + 1}` : ""} / {total}</span>
        <button type="button" class="next-find" aria-label={m.next_find()} onclick={() => (index = (index + count) % total)}>
          <Icon name="arrow" />
        </button>
      </div>
    {/if}
    {#if picks}
      <div class="finds" style:--finds={count} style:--nav={paged ? `${navWidth + 8}px` : "0px"}>
        {#each shown as pick (pick.key)}
          {@const kind = kinds[pick.kind]}
          <div class="find">
            <p class="kind"><Icon name={kind.icon} size={16} /><span>{kind.label()}</span></p>
            {#if pick.kind === "outside"}
              <!-- The list may have been fetched again since. -->
              {@const item = weekly.find(pick.item.mbid) ?? pick.item}
              <div class="fresh-album">
                <Cover albumId={seed(item.mbid)} hasCover src={releaseCoverUrl(item.mbid)} size={coverSize} />
                <div class="fresh-meta">
                  <h3>
                    {#if item.artistMbid}
                      <a href={`/requests/artist/${item.artistMbid}`}>{item.title}</a>
                    {:else}
                      {item.title}
                    {/if}
                  </h3>
                  <div>{item.artist}{item.year ? ` · ${item.year}` : ""}</div>
                </div>
              </div>
              <p class="why"><b>{m.fresh_why()}</b> {m.fresh_reason_similar({ artist: item.via })}</p>
              <div class="fresh-actions">
                {#if item.status === "none"}
                  <button type="button" class="btn on-block" disabled={wishing === item.mbid} onclick={() => wish(item)}>
                    {session.isAdmin ? m.req_btn_wish() : m.req_btn_request()}
                  </button>
                {:else}
                  <span class="status">
                    <Icon name={item.status === "requested" ? "clock" : "check"} size={16} />
                    {item.status === "requested" ? m.req_status_requested() : item.status === "library" ? m.req_in_library() : m.req_status_wanted()}
                  </span>
                {/if}
                {#if item.artistMbid}
                  <a class="btn on-block-outline" href={`/requests/artist/${item.artistMbid}`} aria-label={m.weekly_discography({ name: item.artist })}>
                    {m.req_open_discography()}
                  </a>
                {/if}
              </div>
            {:else}
              <div class="fresh-album">
                <Cover albumId={pick.album.id} hasCover={pick.album.hasCover} rev={pick.album.coverRev} size={coverSize} />
                <div class="fresh-meta">
                  <h3><a href={`/albums/${pick.album.id}`}>{pick.album.title}</a></h3>
                  <div>
                    <a href={`/artists/${pick.album.artist.id}`}>{pick.album.artist.name}</a>{pick.album.year ? ` · ${pick.album.year}` : ""}
                  </div>
                </div>
              </div>
              <p class="why">
                <b>{m.fresh_why()}</b>
                {#if pick.kind === "rediscover"}
                  {rediscoverReason(pick.found)}
                {:else}
                  {pick.reason ? m.fresh_reason_similar({ artist: pick.reason.artistName ?? "" }) : m.fresh_reason()}
                {/if}
              </p>
              <div class="fresh-actions">
                <button type="button" class="btn on-block" onclick={() => playAlbum(pick.album.id)}>{m.play()}</button>
                <button type="button" class="btn on-block-outline" onclick={() => artistRadio(pick.album.artist.id)}>{m.artist_radio()}</button>
              </div>
            {/if}
          </div>
        {/each}
      </div>
    {:else}
      <div class="kind" aria-hidden="true"></div>
      <div class="fresh-album skeleton" aria-hidden="true"></div>
    {/if}
  </section>
{/if}

<style>
  .fresh {
    position: relative;
    background: var(--fj-block);
    color: var(--fj-on-block);
    border-radius: 24px;
    padding: 24px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  /* In the line of the kind labels, without making it higher. */
  .nav {
    position: absolute;
    top: 14px;
    right: 24px;
    z-index: 1;
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 14px;
    font-weight: 600;
    white-space: nowrap;
  }
  .finds {
    flex: 1;
    display: grid;
    grid-template-columns: repeat(var(--finds), minmax(0, 1fr));
    grid-template-rows: auto auto 1fr auto;
    column-gap: 32px;
  }
  /* The columns share their rows, so a long title moves all of them alike. */
  .find {
    display: grid;
    grid-row: span 4;
    grid-template-rows: subgrid;
    row-gap: 16px;
    min-width: 0;
  }
  .kind {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    min-height: 24px;
    margin: 0;
    font-size: 14px;
    font-weight: 600;
    line-height: 1.25;
  }
  .kind :global(svg) {
    flex-shrink: 0;
  }
  /* The last column leaves room for the counter and the arrow. */
  .find:last-child .kind {
    padding-right: var(--nav);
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
  .fresh a:not(.btn):hover {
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
  .status {
    min-height: 44px;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding-right: 12px;
    font-size: 15px;
    font-weight: 600;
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
  @media (min-width: 1281px) {
    .fresh {
      padding: 22px 26px;
      gap: 14px;
    }
    .nav {
      top: 12px;
      right: 26px;
    }
    .find {
      row-gap: 14px;
    }
  }
</style>
