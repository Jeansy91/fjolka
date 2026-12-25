<script lang="ts">
  // Discover: up to three tiles side by side, each of its own kind with its own
  // list to page through: an album by an artist never played, one not heard for
  // a long time, and one that is not in the library.
  import { untrack } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, releaseCoverUrl, type Album, type FreshAlbum, type RediscoveredAlbum, type WeeklyItem } from "../../lib/api";
  import { ago } from "../../lib/format";
  import { player } from "../../lib/player.svelte";
  import { prefs } from "../../lib/prefs.svelte";
  import { requests } from "../../lib/requests.svelte";
  import { RowScroll } from "../../lib/rowScroll.svelte";
  import { session } from "../../lib/session.svelte";
  import { fitColumns } from "../../lib/tiles";
  import { toast } from "../../lib/toast.svelte";
  import { weekly } from "../../lib/weekly.svelte";
  import Cover from "../library/Cover.svelte";
  import Icon from "../ui/Icon.svelte";

  type Pick =
    | { kind: "fresh"; key: string; album: Album; reason: FreshAlbum["reason"] }
    | { kind: "rediscover"; key: string; album: Album; found: RediscoveredAlbum }
    | { kind: "outside"; key: string; item: WeeklyItem };

  type Kind = Pick["kind"];

  const MAX = 5;
  // A slow weekly list is left out rather than holding up the tiles.
  const WEEKLY_WAIT = 2500;

  // The list of every kind that has one, in the order of the tiles.
  let lists = $state.raw<Pick[][] | null>(null);
  let index = $state<Record<Kind, number>>({ fresh: 0, rediscover: 0, outside: 0 });
  let announcement = $state("");

  // The random finds come after the ones with a reason. An album that is both
  // fresh and to rediscover is left to the latter.
  function sort(fresh: FreshAlbum[], old: RediscoveredAlbum[], outside: WeeklyItem[]): Pick[][] {
    const again = old.slice(0, MAX);
    const taken = new Set(again.map((o) => o.album.id));
    const unheard = [...fresh.filter((f) => f.reason), ...fresh.filter((f) => !f.reason)].filter((f) => !taken.has(f.album.id));
    const all: Pick[][] = [
      unheard.slice(0, MAX).map((f) => ({ kind: "fresh", key: `album:${f.album.id}`, album: f.album, reason: f.reason })),
      again.map((o) => ({ kind: "rediscover", key: `album:${o.album.id}`, album: o.album, found: o })),
      outside.slice(0, MAX).map((item) => ({ kind: "outside", key: `mbid:${item.mbid}`, item })),
    ];
    return all.filter((l) => l.length);
  }

  // Without downloads there is no tile for music outside the library. Derived, so
  // that learning they are set up does not fetch the tiles again.
  const off = $derived(requests.configured === false);

  // Everything is waited for before the tiles fill, so it does not jump.
  $effect(() => {
    const ctrl = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const wished = off ? undefined : untrack(() => weekly.load());
    Promise.all([
      api.freshAlbums(7, ctrl.signal).catch(() => []),
      api.rediscoverAlbums(5, ctrl.signal).catch(() => []),
      Promise.race([wished, new Promise<void>((done) => (timer = setTimeout(done, WEEKLY_WAIT)))]),
    ]).then(([fresh, old]) => {
      clearTimeout(timer);
      if (ctrl.signal.aborted) return;
      const canWish = requests.usable && weekly.phase === "ok" && (requests.info?.online ?? true);
      const outside = canWish ? (weekly.data?.items.filter((i) => i.status === "none") ?? []) : [];
      lists = sort(fresh, old, outside);
      index = { fresh: 0, rediscover: 0, outside: 0 };
    });
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  });

  // All tiles side by side while each gets MIN; otherwise a row to scroll, in
  // which the next tile peeks in.
  const MIN = 300;
  const PEEK = 28;
  let width = $state(0);
  const rowScroll = new RowScroll();
  let windowWidth = $state(window.innerWidth);
  // As in the styles below.
  const phone = $derived(windowWidth <= 720);
  const gap = $derived(phone ? 16 : 24);
  const skeletons = $derived(off ? 2 : 3);
  const count = $derived(lists ? lists.length : skeletons);
  const fit = $derived(Math.max(1, fitColumns(width, MIN, gap)));
  const scrolls = $derived(count > fit);
  // On a phone the row reaches to the screen edges, which shows the peek.
  const column = $derived(
    !scrolls ? "minmax(0, 1fr)" : `${Math.max(0, phone && fit === 1 ? width - PEEK : (width - fit * gap - PEEK) / fit)}px`,
  );
  const shown = $derived((lists ?? []).map((list) => ({ pick: list[index[list[0].kind] % list.length], more: list.length > 1 })));

  function next(kind: Kind) {
    const list = lists?.find((l) => l[0].kind === kind);
    if (!list) return;
    index[kind] = (index[kind] + 1) % list.length;
    const pick = list[index[kind]];
    const title = pick.kind === "outside" ? `${pick.item.title}, ${pick.item.artist}` : `${pick.album.title}, ${pick.album.artist.name}`;
    announcement = `${kinds[kind].label()}: ${title}`;
  }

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

  // Picks the placeholder of the cover. The fifth one has the colour of the
  // tile and would leave only its shape.
  const seed = (mbid: string) => [...mbid].reduce((n, c) => (n * 31 + c.charCodeAt(0)) % 1000003, 7) % 4;
</script>

<svelte:window bind:innerWidth={windowWidth} />

{#if lists === null || lists.length}
  <section class="fresh" aria-labelledby="picks-title" bind:clientWidth={width}>
    <h2 class="visually-hidden" id="picks-title">{m.picks_title()}</h2>
    <p class="visually-hidden" role="status">{announcement}</p>
    <div class="row fade-row bleeds" class:scrolls style:--column={column} {@attach rowScroll.attach}>
      {#if lists}
        {#each shown as { pick, more } (pick.kind)}
          {@const kind = kinds[pick.kind]}
          <div class="find">
            <p class="kind" class:more><Icon name={kind.icon} size={16} /><span>{kind.label()}</span></p>
            {#if more}
              <button type="button" class="next-find" aria-label={m.next_pick({ kind: kind.label() })} onclick={() => next(pick.kind)}>
                <Icon name="arrow" />
              </button>
            {/if}
            {#if pick.kind === "outside"}
              <!-- The list may have been fetched again since. -->
              {@const item = weekly.find(pick.item.mbid) ?? pick.item}
              <div class="fresh-album">
                <Cover albumId={seed(item.mbid)} hasCover src={releaseCoverUrl(item.mbid)} size="var(--cover)" sizes="96px" />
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
                <Cover albumId={pick.album.id} hasCover={pick.album.hasCover} rev={pick.album.coverRev} size="var(--cover)" sizes="96px" />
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
      {:else}
        {#each Array(skeletons) as _, i (i)}<div class="find skeleton" aria-hidden="true"></div>{/each}
      {/if}
    </div>
  </section>
{/if}

<style>
  .fresh {
    display: grid;
    min-width: 0;
  }
  /* The tiles share their rows, so a long title moves all of them alike. */
  .row {
    display: grid;
    grid-auto-flow: column;
    grid-auto-columns: var(--column);
    grid-template-rows: auto auto 1fr auto;
    column-gap: 24px;
    min-width: 0;
  }
  .row.scrolls {
    overflow-x: auto;
    scroll-snap-type: x proximity;
    /* Room for focus rings, and a little air above the scrollbar. */
    padding: 5px 5px 10px;
    margin: -5px;
    scroll-padding-inline: var(--fj-fade-width);
  }
  .find {
    position: relative;
    display: grid;
    grid-row: span 4;
    grid-template-rows: subgrid;
    row-gap: 14px;
    min-width: 0;
    padding: 22px 24px;
    border-radius: 24px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    scroll-snap-align: start;
  }
  /* About as high as a filled tile. */
  .find.skeleton {
    display: block;
    min-height: 272px;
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
  /* Room for the arrow. */
  .kind.more {
    padding-right: 52px;
  }
  .fresh-album {
    container-type: inline-size;
    display: flex;
    gap: 18px;
    align-items: center;
    min-width: 0;
  }
  .fresh-album > :global(*) {
    --cover: 96px;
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
  /* In tiles narrower than 360px. */
  @container (max-width: 311px) {
    .fresh-album > :global(*) {
      --cover: 80px;
    }
    .fresh-meta h3 {
      font-size: 22px;
    }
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
  /* In the line of the label, without making it higher. */
  .next-find {
    position: absolute;
    top: 12px;
    right: 24px;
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
  @media (max-width: 720px) {
    .row {
      column-gap: 16px;
    }
    .row.scrolls {
      margin-inline: calc(-1 * var(--fj-gutter));
      padding-inline: var(--fj-gutter);
      scroll-padding-inline: var(--fj-gutter);
    }
  }
</style>
