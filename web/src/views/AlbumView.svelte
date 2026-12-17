<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, type AlbumDetail } from "../lib/api";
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
  const discs = $derived(album ? [...new Set(album.tracks.map((t) => t.discNo ?? 1))] : []);

  // The disc chips stick below the app header; its height differs on phones
  // (two rows), so it is measured. The active chip follows the scroll position.
  let hdr = $state(72);
  let activeDisc = $state(1);
  let barEl = $state<HTMLElement>();
  $effect(() => {
    const header = document.querySelector("header");
    if (!header) return;
    const measure = () => (hdr = header.offsetHeight);
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(header);
    return () => ro.disconnect();
  });
  $effect(() => {
    if (!multiDisc) return;
    discs;
    activeDisc = discs[0] ?? 1;
    const update = () => {
      const line = hdr + (barEl?.offsetHeight ?? 0) + 8;
      let cur = discs[0] ?? 1;
      for (const d of discs) {
        const el = document.getElementById(`disc-${d}`);
        if (el && el.getBoundingClientRect().top <= line) cur = d;
      }
      activeDisc = cur;
    };
    update();
    addEventListener("scroll", update, { passive: true });
    addEventListener("resize", update);
    return () => {
      removeEventListener("scroll", update);
      removeEventListener("resize", update);
    };
  });
  // Keep the active chip visible in the scrollable bar.
  $effect(() => {
    activeDisc;
    barEl?.querySelector<HTMLElement>(".active")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  });
  function goDisc(d: number) {
    activeDisc = d;
    const reduce = matchMedia("(prefers-reduced-motion: reduce)").matches;
    document.getElementById(`disc-${d}`)?.scrollIntoView({ behavior: reduce ? "auto" : "smooth", block: "start" });
  }

  const playingHere = $derived(player.current && album && player.current.album.id === album.id ? player.current.id : null);
</script>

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

    <div class="tracklist" style:--hdr={`${hdr}px`}>
    {#if multiDisc}
      <nav class="discs" aria-label={m.disc_nav()} bind:this={barEl}>
        {#each discs as d (d)}
          <button type="button" class="dchip" class:active={activeDisc === d} aria-current={activeDisc === d ? "true" : undefined} onclick={() => goDisc(d)}>{m.disc({ number: String(d) })}</button>
        {/each}
      </nav>
    {/if}
    <ol class="tracks card">
      {#each album.tracks as t, i (t.id)}
        {#if multiDisc && (i === 0 || (album.tracks[i - 1].discNo ?? 1) !== (t.discNo ?? 1))}
          <li class="disc muted" id={`disc-${t.discNo ?? 1}`}>{m.disc({ number: String(t.discNo ?? 1) })}</li>
        {/if}
        <li class="row">
          <button type="button" class="track" class:current={playingHere === t.id} onclick={() => player.playTracks(album!.tracks, i, `album:${album!.id}`)}>
            <span class="no num muted">{t.trackNo ?? "–"}</span>
            <span class="t">
              <span class="title">{t.title}</span>
              {#if t.artist.id !== album.artist.id}<span class="muted small">{t.artist.name}</span>{/if}
            </span>
            <span class="fmt muted small">{t.format.toUpperCase()}</span>
            <span class="num muted small">{duration(t.durationMs)}</span>
          </button>
          <LikeButton track={t} />
          <TrackMenu tracks={[t]} label={t.title} />
        </li>
      {/each}
    </ol>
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
  .discs {
    position: sticky;
    top: var(--hdr);
    z-index: 5;
    display: flex;
    gap: 8px;
    padding: 10px 0;
    margin-bottom: 4px;
    background: var(--fj-bg);
    overflow-x: auto;
    scrollbar-width: none;
  }
  .dchip {
    flex: none;
    min-height: 36px;
    padding: 0 16px;
    border: 0;
    border-radius: 18px;
    background: transparent;
    box-shadow: 0 0 0 1px var(--fj-line);
    color: var(--fj-muted);
    font: inherit;
    font-size: 14px;
    font-weight: 500;
    white-space: nowrap;
    cursor: pointer;
  }
  .dchip:hover {
    color: var(--fj-text);
  }
  .dchip.active {
    background: var(--fj-block);
    color: var(--fj-on-block);
    box-shadow: none;
    font-weight: 600;
  }
  .disc {
    scroll-margin-top: calc(var(--hdr) + 64px);
    padding: 14px 12px 6px;
    font-size: 13px;
    font-weight: 600;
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
