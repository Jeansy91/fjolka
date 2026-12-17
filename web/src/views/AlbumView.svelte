<script lang="ts">
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, type AlbumDetail, type Track } from "../lib/api";
  import { covers } from "../lib/covers.svelte";
  import { retouch } from "../lib/retouch.svelte";
  import { toast } from "../lib/toast.svelte";
  import { duration } from "../lib/format";
  import { player } from "../lib/player.svelte";
  import { session } from "../lib/session.svelte";
  import Cover from "../components/Cover.svelte";
  import CoverPicker from "../components/CoverPicker.svelte";
  import RetouchDialog from "../components/RetouchDialog.svelte";
  import Icon from "../components/Icon.svelte";
  import TrackMenu from "../components/TrackMenu.svelte";
  import LikeButton from "../components/LikeButton.svelte";
  import AlbumCard from "../components/AlbumCard.svelte";
  import MusicBrainzLink from "../components/MusicBrainzLink.svelte";
  import NotFound from "./NotFound.svelte";

  let { id }: { id: number } = $props();

  let album = $state<AlbumDetail | null>(null);
  let status = $state<"loading" | "ok" | "missing" | "error">("loading");
  let picking = $state(false);
  let retouching = $state(false);

  // Only admins can retouch; ask once whether the optional service is there.
  $effect(() => {
    if (session.isAdmin) retouch.load();
  });

  async function restoreOriginal() {
    if (!album) return;
    try {
      const p = await api.retouchRestore(album.id);
      covers.set(album.id, p.rev);
      album.coverRev = p.rev;
      album.coverRetouched = false;
      toast.show(m.retouch_restored());
    } catch {
      toast.show(m.retouch_restore_failed());
    }
  }

  // Cover actions (admins): one action is a direct button, several open a menu.
  const coverActions = $derived.by(() => {
    if (!album || !session.isAdmin) return [];
    const list: { icon: "image" | "wand" | "restore"; label: string; run: () => void }[] = [
      { icon: "image", label: m.cover_change(), run: () => (picking = true) },
    ];
    if (retouch.ready && album.hasCover && !album.coverRetouched) list.push({ icon: "wand", label: m.retouch_remove_logo(), run: () => (retouching = true) });
    if (album.coverRetouched) list.push({ icon: "restore", label: m.retouch_restore(), run: restoreOriginal });
    return list;
  });
  let menuOpen = $state(false);
  let coverRoot = $state<HTMLElement>();
  let coverBtn = $state<HTMLButtonElement>();

  function coverClick() {
    if (coverActions.length === 1) {
      coverActions[0].run();
      return;
    }
    menuOpen = !menuOpen;
    if (menuOpen) queueMicrotask(() => coverRoot?.querySelector<HTMLElement>('[role="menuitem"]')?.focus());
  }
  function runCoverAction(run: () => void) {
    menuOpen = false;
    run();
  }
  function coverKey(e: KeyboardEvent) {
    if (e.key === "Escape" && menuOpen) {
      e.stopPropagation();
      menuOpen = false;
      coverBtn?.focus();
    }
  }
  function coverFocusOut(e: FocusEvent) {
    if (e.relatedTarget && !coverRoot?.contains(e.relatedTarget as Node)) menuOpen = false;
  }
  // A click or tap elsewhere closes the menu.
  $effect(() => {
    if (!menuOpen) return;
    const away = (e: PointerEvent) => {
      if (!coverRoot?.contains(e.target as Node)) menuOpen = false;
    };
    addEventListener("pointerdown", away);
    return () => removeEventListener("pointerdown", away);
  });

  $effect(() => {
    const ctrl = new AbortController();
    status = "loading";
    api
      .album(id, ctrl.signal)
      .then((a) => {
        album = a;
        status = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        status = e.status === 404 ? "missing" : "error";
      });
    return () => ctrl.abort();
  });

  const multiDisc = $derived(album ? new Set(album.tracks.map((t) => t.discNo ?? 1)).size > 1 : false);
  const groups = $derived.by(() => {
    if (!album) return [];
    const out: { no: number; start: number; count: number; minutes: number }[] = [];
    album.tracks.forEach((t, i) => {
      const no = t.discNo ?? 1;
      const last = out[out.length - 1];
      if (last && last.no === no) {
        last.count++;
        last.minutes += t.durationMs;
      } else out.push({ no, start: i, count: 1, minutes: t.durationMs });
    });
    return out.map((g) => ({ ...g, minutes: Math.max(1, Math.round(g.minutes / 60000)) }));
  });

  // Disc navigation prototypes (?disc=a accordion, ?disc=b side rail) only for
  // big box sets: at least 3 discs and a list taller than about two screens.
  const variant: "a" | "b" = new URLSearchParams(location.search).get("disc") === "b" ? "b" : "a";
  const ROW_H = 56;
  let vh = $state(innerHeight);
  let vw = $state(innerWidth);
  const bigBox = $derived(!!album && groups.length >= 3 && album.tracks.length * ROW_H > 2 * vh);
  const accordion = $derived(bigBox && variant === "a");
  const sideNav = $derived(bigBox && variant === "b");

  // The app header is sticky and its height differs on phones (two rows), so it is measured.
  let hdr = $state(72);
  $effect(() => {
    const header = document.querySelector("header");
    if (!header) return;
    const measure = () => (hdr = header.offsetHeight);
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(header);
    return () => ro.disconnect();
  });

  const playingHere = $derived(player.current && album && player.current.album.id === album.id ? player.current.id : null);

  // Variant A: open discs. Initially the playing disc of this album, else CD 1.
  let openDiscs = $state<number[]>([]);
  let openFor = -1;
  $effect(() => {
    if (!album || !accordion || openFor === album.id) return;
    openFor = album.id;
    const cur = untrack(() => album!.tracks.find((t) => t.id === playingHere));
    openDiscs = [cur ? (cur.discNo ?? 1) : groups[0].no];
  });
  const allOpen = $derived(openDiscs.length >= groups.length);
  function toggleDisc(no: number) {
    openDiscs = openDiscs.includes(no) ? openDiscs.filter((n) => n !== no) : [...openDiscs, no];
  }
  function playDisc(start: number) {
    if (album) player.playTracks(album.tracks, start, `album:${album.id}`);
  }

  // Variant B: the active disc follows the scroll position.
  let activeDisc = $state(1);
  let listInView = $state(false);
  let pickerOpen = $state(false);
  let listEl = $state<HTMLElement>();
  let pillRoot = $state<HTMLElement>();
  $effect(() => {
    if (!sideNav || !listEl) return;
    activeDisc = groups[0].no;
    const update = () => {
      const line = hdr + 16;
      let cur = groups[0].no;
      for (const g of groups) {
        const el = document.getElementById(`disc-${g.no}`);
        if (el && el.getBoundingClientRect().top <= line) cur = g.no;
      }
      activeDisc = cur;
    };
    const heads = groups.map((g) => document.getElementById(`disc-${g.no}`)).filter((e): e is HTMLElement => !!e);
    const io = new IntersectionObserver(update, { rootMargin: `-${hdr + 17}px 0px 0px 0px`, threshold: [0, 1] });
    heads.forEach((h) => io.observe(h));
    const vis = new IntersectionObserver(([e]) => (listInView = e.isIntersecting), { threshold: 0 });
    vis.observe(listEl);
    update();
    return () => {
      io.disconnect();
      vis.disconnect();
    };
  });
  function goDisc(no: number) {
    pickerOpen = false;
    activeDisc = no;
    const reduce = matchMedia("(prefers-reduced-motion: reduce)").matches;
    document.getElementById(`disc-${no}`)?.scrollIntoView({ behavior: reduce ? "auto" : "smooth", block: "start" });
  }
  $effect(() => {
    if (!pickerOpen) return;
    const away = (e: PointerEvent) => {
      if (!pillRoot?.contains(e.target as Node)) pickerOpen = false;
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        pickerOpen = false;
        pillRoot?.querySelector<HTMLElement>(".pill")?.focus();
      }
    };
    addEventListener("pointerdown", away);
    addEventListener("keydown", key);
    return () => {
      removeEventListener("pointerdown", away);
      removeEventListener("keydown", key);
    };
  });
  $effect(() => {
    if (!listInView || vw >= 1100) pickerOpen = false;
  });
</script>

<svelte:window bind:innerHeight={vh} bind:innerWidth={vw} />

{#if status === "missing"}
  <NotFound />
{:else if status === "error"}
  <div class="page"><p class="muted">{m.load_error()}</p></div>
{:else if album}
  <div class="page">
    <header class="album-head">
      <!-- svelte-ignore a11y_no_static_element_interactions (focus tracking and Escape only) -->
      <div class="cover-wrap" class:open={menuOpen} bind:this={coverRoot} onfocusout={coverFocusOut} onkeydown={coverKey}>
        <Cover albumId={album.id} hasCover={album.hasCover} rev={album.coverRev} size="100%" sizes="260px" radius="24px" alt={album.title} />
        {#if coverActions.length}
          <button
            type="button"
            class="cover-btn"
            bind:this={coverBtn}
            title={coverActions.length === 1 ? coverActions[0].label : m.more_actions({ name: album.title })}
            aria-label={coverActions.length === 1 ? coverActions[0].label : m.more_actions({ name: album.title })}
            aria-haspopup={coverActions.length > 1 ? "menu" : undefined}
            aria-expanded={coverActions.length > 1 ? menuOpen : undefined}
            onclick={coverClick}
          >
            <Icon name={coverActions.length === 1 ? "pencil" : "dots"} size={20} />
          </button>
          {#if menuOpen && coverActions.length > 1}
            <div class="cover-menu card" role="menu">
              {#each coverActions as a (a.icon)}
                <button role="menuitem" type="button" onclick={() => runCoverAction(a.run)}><Icon name={a.icon} />{a.label}</button>
              {/each}
            </div>
          {/if}
        {/if}
      </div>
      <div class="info">
        <h1 class="page-title">{album.title}</h1>
        <p class="byline">
          <a href={`/artists/${album.artist.id}`}>{album.artist.name}</a>
          {#if album.year}<span class="muted"> · {album.year}</span>{/if}
          {#if album.genre}<span class="muted"> · {album.genre}</span>{/if}
          <span class="muted num"> · {m.track_count({ count: String(album.trackCount) })} · {duration(album.durationMs)}</span>
          {#if album.mbid}<span class="muted"> ·&nbsp;</span><MusicBrainzLink kind="release" mbid={album.mbid} name={album.title} />{/if}
        </p>
        <div class="actions">
          <button type="button" class="btn btn-primary" onclick={() => player.playTracks(album!.tracks, 0, `album:${album!.id}`)}>
            <Icon name="play" size={16} />
            {m.play_all()}
          </button>
          <TrackMenu tracks={album.tracks} label={album.title} />
        </div>
      </div>
    </header>

    {#snippet row(t: Track, i: number)}
      <li class="row">
        <button type="button" class="track" class:current={playingHere === t.id} onclick={() => player.playTracks(album!.tracks, i, `album:${album!.id}`)}>
          <span class="no num muted">{t.trackNo ?? "–"}</span>
          <span class="t">
            <span class="title">{t.title}</span>
            {#if t.artist.id !== album!.artist.id}<span class="muted small">{t.artist.name}</span>{/if}
          </span>
          <span class="fmt muted small">{t.format.toUpperCase()}</span>
          <span class="num muted small">{duration(t.durationMs)}</span>
        </button>
        <LikeButton track={t} />
        <TrackMenu tracks={[t]} label={t.title} />
      </li>
    {/snippet}

    <div class="tracklist" style:--hdr={`${hdr}px`}>
      {#if accordion}
        <div class="expand-all">
          <button type="button" class="linkbtn" onclick={() => (openDiscs = allOpen ? [] : groups.map((g) => g.no))}>
            {allOpen ? m.disc_collapse_all() : m.disc_expand_all()}
          </button>
        </div>
        <div class="tracks card accordion">
          {#each groups as g (g.no)}
            {@const open = openDiscs.includes(g.no)}
            <section class="dgroup">
              <div class="dhead" id={`disc-${g.no}`}>
                <button type="button" class="dtoggle" aria-expanded={open} aria-controls={`discbody-${g.no}`} onclick={() => toggleDisc(g.no)}>
                  <span class="chev" class:open><Icon name="chevron" size={18} /></span>
                  <span class="dname">{m.disc({ number: String(g.no) })}</span>
                  <span class="muted small dmeta">{m.disc_meta({ count: String(g.count), minutes: String(g.minutes) })}</span>
                </button>
                <button type="button" class="dplay" title={m.disc_play({ number: String(g.no) })} aria-label={m.disc_play({ number: String(g.no) })} onclick={() => playDisc(g.start)}>
                  <Icon name="play" size={14} />
                </button>
              </div>
              <div class="dbody" class:open id={`discbody-${g.no}`} role="region" aria-label={m.disc({ number: String(g.no) })}>
                <ol class="dinner">
                  {#each album.tracks.slice(g.start, g.start + g.count) as t, k (t.id)}
                    {@render row(t, g.start + k)}
                  {/each}
                </ol>
              </div>
            </section>
          {/each}
        </div>
      {:else}
        <div class="layout" class:withrail={sideNav} bind:this={listEl}>
          <ol class="tracks card">
            {#each album.tracks as t, i (t.id)}
              {#if multiDisc && (i === 0 || (album.tracks[i - 1].discNo ?? 1) !== (t.discNo ?? 1))}
                <li class="disc muted" id={`disc-${t.discNo ?? 1}`}>{m.disc({ number: String(t.discNo ?? 1) })}</li>
              {/if}
              {@render row(t, i)}
            {/each}
          </ol>
          {#if sideNav}
            <nav class="rail" aria-label={m.disc_nav()}>
              {#each groups as g (g.no)}
                <button type="button" class="ritem" class:active={activeDisc === g.no} aria-current={activeDisc === g.no ? "true" : undefined} onclick={() => goDisc(g.no)}>
                  <span>{m.disc({ number: String(g.no) })}</span>
                  <span class="rcount num">{g.count}</span>
                </button>
              {/each}
            </nav>
          {/if}
        </div>
      {/if}

      {#if sideNav && listInView}
        <div class="pillwrap" bind:this={pillRoot}>
          {#if pickerOpen}
            <div class="picker card" role="menu" aria-label={m.disc_nav()}>
              {#each groups as g (g.no)}
                <button type="button" role="menuitem" class="ritem" class:active={activeDisc === g.no} onclick={() => goDisc(g.no)}>
                  <span>{m.disc({ number: String(g.no) })}</span>
                  <span class="rcount num">{m.track_count({ count: String(g.count) })}</span>
                </button>
              {/each}
            </div>
          {/if}
          <button type="button" class="pill" aria-haspopup="menu" aria-expanded={pickerOpen} onclick={() => (pickerOpen = !pickerOpen)}>
            {m.disc({ number: String(activeDisc) })}
            <Icon name="chevron" size={16} />
          </button>
        </div>
      {/if}
    </div>

    {#if album.moreByArtist.length}
      <section class="more">
        <h2 class="section-title">{m.more_by({ name: album.artist.name })}</h2>
        <div class="album-grid">
          {#each album.moreByArtist.slice(0, 6) as a (a.id)}
            <AlbumCard album={a} />
          {/each}
        </div>
      </section>
    {/if}
  </div>
{/if}

{#if picking && album}
  <CoverPicker
    albumId={album.id}
    title={album.title}
    hasRelease={album.releaseGroupMbid !== null}
    onclose={() => (picking = false)}
    onchanged={(c) => {
      if (album) {
        album.coverRev = c.coverRev;
        album.hasCover = c.hasCover;
        album.coverRetouched = false; // any pick replaces the retouched image
      }
    }}
  />
{/if}

{#if retouching && album}
  <RetouchDialog
    albumId={album.id}
    title={album.title}
    onclose={() => (retouching = false)}
    onchanged={(c) => {
      if (album && c.kind === "applied") {
        album.coverRev = c.coverRev;
        album.coverRetouched = true;
      }
    }}
  />
{/if}

<style>
  .album-head {
    display: flex;
    gap: 32px;
    align-items: flex-end;
    margin-bottom: 32px;
  }
  .cover-wrap {
    position: relative;
    flex-shrink: 0;
    width: clamp(160px, 22vw, 260px);
  }
  .cover-btn {
    position: absolute;
    right: 10px;
    bottom: 10px;
    width: 44px;
    height: 44px;
    border: 0;
    border-radius: 22px;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--fj-surface);
    color: var(--fj-text);
    box-shadow: 0 2px 10px rgb(0 0 0 / 0.3);
    transition:
      opacity 0.15s,
      transform 0.15s;
  }
  .cover-btn:hover {
    transform: scale(1.06);
  }
  .cover-btn:focus-visible {
    outline: 3px solid var(--fj-text);
    outline-offset: 2px;
  }
  @media (hover: hover) {
    .cover-btn {
      opacity: 0;
    }
    .cover-wrap:hover .cover-btn,
    .cover-wrap:focus-within .cover-btn,
    .cover-wrap.open .cover-btn {
      opacity: 1;
    }
  }
  .cover-menu {
    position: absolute;
    right: 10px;
    bottom: 62px;
    min-width: 250px;
    padding: 6px;
    display: flex;
    flex-direction: column;
    z-index: 20;
    box-shadow: 0 16px 40px -16px rgb(0 0 0 / 0.35);
  }
  .cover-menu button {
    height: 44px;
    padding: 0 12px;
    border: 0;
    border-radius: 12px;
    background: transparent;
    text-align: left;
    font-size: 15px;
    display: flex;
    align-items: center;
    gap: 12px;
    white-space: nowrap;
  }
  .cover-menu button:hover,
  .cover-menu button:focus-visible {
    background: var(--fj-tint);
  }
  .info {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
  }
  .page-title {
    overflow-wrap: anywhere;
  }
  .byline {
    margin: 0;
    font-size: 16px;
  }
  .byline a {
    font-weight: 600;
  }
  .byline a:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .more {
    margin-top: 48px;
  }
  .more .section-title {
    margin-bottom: 16px;
  }
  .actions :global(.dots) {
    box-shadow: 0 0 0 1px var(--fj-line);
    color: var(--fj-text);
  }
  .actions {
    margin-top: 8px;
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .tracks {
    list-style: none;
    margin: 0;
    padding: 8px;
  }
  .disc {
    scroll-margin-top: calc(var(--hdr) + 12px);
    padding: 14px 12px 6px;
    font-size: 13px;
    font-weight: 600;
  }
  .layout.withrail {
    display: block;
  }
  .rail,
  .pillwrap {
    display: none;
  }
  .expand-all {
    display: flex;
    justify-content: flex-end;
    margin-bottom: 6px;
  }
  .linkbtn {
    border: 0;
    background: transparent;
    padding: 6px 4px;
    font: inherit;
    font-size: 14px;
    color: var(--fj-muted);
    cursor: pointer;
  }
  .linkbtn:hover {
    color: var(--fj-text);
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .accordion {
    padding: 4px 8px;
  }
  .dgroup + .dgroup {
    border-top: 1px solid var(--fj-line);
  }
  .dhead {
    display: flex;
    align-items: center;
    gap: 4px;
    scroll-margin-top: calc(var(--hdr) + 12px);
  }
  .dtoggle {
    flex: 1;
    min-width: 0;
    min-height: 52px;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 0 12px;
    border: 0;
    border-radius: 14px;
    background: transparent;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .dtoggle:hover {
    background: var(--fj-bg);
  }
  .dname {
    font-weight: 600;
  }
  .dmeta {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .chev {
    display: flex;
    transition: transform 0.2s;
    transform: rotate(-90deg);
  }
  .chev.open {
    transform: none;
  }
  .dplay {
    flex: none;
    width: 36px;
    height: 36px;
    margin-right: 6px;
    border: 0;
    border-radius: 18px;
    display: flex;
    align-items: center;
    justify-content: center;
    background: transparent;
    box-shadow: 0 0 0 1px var(--fj-line);
    color: var(--fj-text);
    cursor: pointer;
  }
  .dplay:hover {
    background: var(--fj-tint);
  }
  .dbody {
    display: grid;
    grid-template-rows: 0fr;
    visibility: hidden;
    transition:
      grid-template-rows 0.25s ease,
      visibility 0.25s;
  }
  .dbody.open {
    grid-template-rows: 1fr;
    visibility: visible;
  }
  .dinner {
    list-style: none;
    margin: 0;
    padding: 0;
    min-height: 0;
    overflow: hidden;
  }
  .dbody.open .dinner {
    padding-bottom: 6px;
  }
  .ritem {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    width: 100%;
    min-height: 38px;
    padding: 0 12px;
    border: 0;
    border-radius: 12px;
    background: transparent;
    color: var(--fj-muted);
    font: inherit;
    font-size: 14px;
    text-align: left;
    cursor: pointer;
  }
  .ritem:hover {
    color: var(--fj-text);
    background: var(--fj-bg);
  }
  .ritem.active {
    background: var(--fj-tint);
    color: var(--fj-text);
    font-weight: 600;
  }
  .rcount {
    font-size: 13px;
    font-weight: 400;
    color: var(--fj-muted);
  }
  .pillwrap {
    display: block;
    position: fixed;
    right: 16px;
    bottom: calc(var(--fj-player-h) + 16px);
    z-index: 15;
  }
  .pill {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 44px;
    padding: 0 16px;
    border: 0;
    border-radius: 22px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    font: inherit;
    font-size: 15px;
    font-weight: 600;
    box-shadow: 0 4px 16px rgb(0 0 0 / 0.3);
    cursor: pointer;
  }
  .picker {
    position: absolute;
    right: 0;
    bottom: 54px;
    width: 230px;
    max-height: min(60vh, 480px);
    overflow-y: auto;
    padding: 6px;
    box-shadow: 0 16px 40px -16px rgb(0 0 0 / 0.35);
  }
  .picker .ritem {
    min-height: 44px;
  }
  @media (min-width: 1100px) {
    .layout.withrail {
      display: grid;
      grid-template-columns: minmax(0, 1fr) 160px;
      gap: 24px;
      align-items: start;
    }
    .rail {
      display: flex;
      flex-direction: column;
      gap: 2px;
      position: sticky;
      top: calc(var(--hdr) + 16px);
      max-height: calc(100vh - var(--hdr) - var(--fj-player-h) - 32px);
      overflow-y: auto;
    }
    .pillwrap {
      display: none;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .dbody,
    .chev {
      transition: none;
    }
  }
  .row {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .track {
    flex: 1;
    min-width: 0;
    display: grid;
    grid-template-columns: 36px minmax(0, 1fr) auto 52px;
    align-items: center;
    gap: 12px;
    min-height: 52px;
    padding: 6px 12px;
    border: 0;
    border-radius: 14px;
    background: transparent;
    text-align: left;
  }
  .track:hover {
    background: var(--fj-bg);
  }
  .track.current {
    background: var(--fj-tint);
  }
  .track.current .title {
    font-weight: 700;
  }
  .no {
    text-align: right;
  }
  .t {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .title {
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .small {
    font-size: 13px;
  }
  .num.small {
    text-align: right;
  }
  @media (max-width: 720px) {
    .cover-menu {
      right: auto;
      left: 10px;
    }
    .album-head {
      flex-direction: column;
      align-items: flex-start;
      gap: 20px;
    }
    .fmt {
      display: none;
    }
    .track {
      grid-template-columns: 28px minmax(0, 1fr) 48px;
    }
  }
</style>
