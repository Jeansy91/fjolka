<script lang="ts">
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import StatusChip from "../components/ui/StatusChip.svelte";
  import { api, ApiError, type AlbumDetail, type Track, type UpgradeState } from "../lib/api";
  import { covers } from "../lib/covers.svelte";
  import { retouch } from "../lib/retouch.svelte";
  import { toast } from "../lib/toast.svelte";
  import { duration } from "../lib/format";
  import { player } from "../lib/player.svelte";
  import { session } from "../lib/session.svelte";
  import Cover from "../components/library/Cover.svelte";
  import CoverPicker from "../components/library/CoverPicker.svelte";
  import RetouchDialog from "../components/library/RetouchDialog.svelte";
  import SquareCoverDialog from "../components/library/SquareCoverDialog.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import TrackMenu from "../components/library/TrackMenu.svelte";
  import LosslessTag from "../components/library/LosslessTag.svelte";
  import { prefs } from "../lib/prefs.svelte";
  import LikeButton from "../components/library/LikeButton.svelte";
  import AlbumCard from "../components/library/AlbumCard.svelte";
  import InfoDialog from "../components/library/InfoDialog.svelte";
  import NotFound from "./NotFound.svelte";
  import DeleteAlbumDialog from "../components/library/DeleteAlbumDialog.svelte";
  import { downloads } from "../lib/downloads.svelte";
  import DownloadButton from "../components/library/DownloadButton.svelte";
  import OfflineNotice from "../components/ui/OfflineNotice.svelte";
  import OnDevice from "../components/library/OnDevice.svelte";

  let { id }: { id: number } = $props();

  let album = $state<AlbumDetail | null>(null);
  let status = $state<"loading" | "ok" | "missing" | "error">("loading");
  let picking = $state(false);
  let squaring = $state(false);
  let retouching = $state(false);
  let showInfo = $state(false);
  // The album the delete dialog is about; the page may show another one by then.
  let deleting = $state.raw<AlbumDetail | null>(null);

  // Only admins can retouch; ask once whether the optional service is there.
  $effect(() => {
    if (session.isAdmin) retouch.load();
  });

  // Admins can ask for a better copy of albums that were imported or scanned in a lower quality.
  let upgrade = $state<UpgradeState | null>(null);
  $effect(() => {
    upgrade = null;
    if (!session.isAdmin || !album?.releaseGroupMbid) return;
    const ctrl = new AbortController();
    api
      .albumUpgrade(album.id, ctrl.signal)
      .then((u) => (upgrade = u))
      .catch(() => {});
    return () => ctrl.abort();
  });
  const upgradeSearching = $derived(!upgrade?.possible && !!upgrade?.searching);
  // Album with a request in flight, against double clicks.
  let asking: number | null = null;
  async function askUpgrade() {
    if (!album || !upgrade?.possible || asking === album.id) return;
    const albumId = album.id;
    asking = albumId;
    try {
      await api.requestUpgrade(albumId);
      toast.show(m.album_upgrade_started());
      // Another album may be on screen by now; leave its state alone.
      if (album?.id === albumId && upgrade) upgrade = { ...upgrade, possible: false, searching: true };
      // The request went through, so a failed refresh is not an error.
      const fresh = await api.albumUpgrade(albumId).catch(() => null);
      if (fresh && album?.id === albumId) upgrade = fresh;
    } catch (e) {
      const code = e instanceof ApiError ? e.code : "";
      toast.show(
        code === "not_below_cutoff" ? m.album_upgrade_not_below() : code === "unknown_quality" ? m.album_upgrade_unknown() : code === "no_mbid" ? m.album_upgrade_no_mbid() : m.error_generic(),
      );
    } finally {
      if (asking === albumId) asking = null;
    }
  }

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
    if (!album || !session.isAdmin || downloads.offline) return [];
    const list: { icon: "image" | "crop" | "wand" | "restore"; label: string; run: () => void }[] = [
      { icon: "image", label: m.cover_change(), run: () => (picking = true) },
    ];
    if (album.hasCover) list.push({ icon: "crop", label: m.square_action(), run: () => (squaring = true) });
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

  // Big box sets (at least 3 discs, list taller than about two screens) get a
  // collapsible disc accordion; otherwise plain "CD n" headings.
  const ROW_H = 56;
  let vh = $state(innerHeight);
  const accordion = $derived(!!album && groups.length >= 3 && album.tracks.length * ROW_H > 2 * vh);

  const playingHere = $derived(player.current && album && player.current.album.id === album.id ? player.current.id : null);

  // Open discs, reset per album: the disc with the playing track, else the first.
  let openDiscs = $state<number[]>([]);
  let openFor = -1;
  $effect(() => {
    if (!album || openFor === album.id) return;
    openFor = album.id;
    const cur = untrack(() => album!.tracks.find((t) => t.id === playingHere));
    openDiscs = [cur ? (cur.discNo ?? 1) : (groups[0]?.no ?? 1)];
  });
  const allOpen = $derived(groups.length > 0 && groups.every((g) => openDiscs.includes(g.no)));
  function toggleDisc(no: number) {
    openDiscs = openDiscs.includes(no) ? openDiscs.filter((n) => n !== no) : [...openDiscs, no];
  }
  // One line per format, with the bitrate (kbit/s) or its range where known.
  // Lossless and lossy files of one extension (M4A) get their own lines.
  const formats = $derived.by(() => {
    const groups = new Map<string, { name: string; lossless: boolean; rates: number[] }>();
    for (const t of album?.tracks ?? []) {
      const name = t.format.toUpperCase();
      const key = `${name} ${t.lossless}`;
      const group = groups.get(key) ?? { name, lossless: t.lossless, rates: [] };
      if (t.bitrate) group.rates.push(t.bitrate);
      groups.set(key, group);
    }
    return [...groups.values()].map(({ name, lossless, rates }) => {
      const parts = [name];
      if (rates.length) {
        const min = Math.min(...rates);
        const max = Math.max(...rates);
        parts.push(`${min === max ? min : `${min}–${max}`} kbit/s`);
      }
      if (lossless) parts.push(m.lossless());
      return parts.join(", ");
    });
  });

  // Only some songs are lossless: the header has no tag, so phones show it in the rows.
  const partlyLossless = $derived(!!album && !album.lossless && album.tracks.some((t) => prefs.tagged(t)));

  const infoRows = $derived(
    album
      ? [
          { label: m.info_artist(), value: album.artist.name },
          { label: m.info_year(), value: album.year ? String(album.year) : "" },
          { label: m.info_genre(), value: album.genre ?? "" },
          { label: m.info_songs(), value: String(album.trackCount) },
          { label: m.info_discs(), value: groups.length > 1 ? String(groups.length) : "" },
          { label: m.info_duration(), value: duration(album.durationMs) },
          { label: m.info_format(), value: formats.join("\n") },
        ]
      : [],
  );
  const infoLinks = $derived([
    ...(album?.mbid ? [{ label: m.info_mb_release(), href: `https://musicbrainz.org/release/${album.mbid}` }] : []),
    ...(album?.releaseGroupMbid ? [{ label: m.info_mb_release_group(), href: `https://musicbrainz.org/release-group/${album.releaseGroupMbid}` }] : []),
  ]);

  // Starts at the disc's first track and continues with the following discs.
  function playDisc(start: number) {
    if (album) player.playTracks(album.tracks, start, `album:${album.id}`);
  }
</script>

<svelte:window bind:innerHeight={vh} />

{#if downloads.offline && (status === "missing" || status === "error")}
  <OfflineNotice />
{:else if status === "missing"}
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
          {#if prefs.tagged(album)}<span class="quality"><LosslessTag /></span>{/if}
        </p>
        {#if upgrade?.clean}
          <span class="edition" title={m.album_upgrade_clean()}><StatusChip tone="info" label={upgrade.searching ? m.album_clean_chip_searching() : m.album_clean_chip()} /></span>
        {/if}
        <div class="actions">
          <button type="button" class="btn btn-primary" onclick={() => player.playTracks(album!.tracks, 0, `album:${album!.id}`)}>
            <Icon name="play" size={16} />
            {m.play_all()}
          </button>
          {#if upgrade?.possible || upgrade?.searching}
            <!-- One element for both states, so size and keyboard focus stay. Both labels share a cell; the wider one sets the width. -->
            <button
              type="button"
              class="btn btn-secondary upgrade"
              class:searching={upgradeSearching}
              aria-disabled={upgradeSearching ? "true" : undefined}
              title={upgradeSearching ? m.album_upgrade_searching() : m.album_upgrade_state({ format: upgrade.formatLabel, cutoff: upgrade.cutoff })}
              onclick={askUpgrade}
            >
              <span class="up-label" class:off={upgradeSearching} aria-hidden={upgradeSearching ? "true" : undefined}>{m.album_upgrade_button()}</span>
              <span class="up-label" class:off={!upgradeSearching} aria-hidden={upgradeSearching ? undefined : "true"}><span class="pulse" aria-hidden="true"></span>{m.album_upgrade_active()}</span>
            </button>
          {/if}
          <DownloadButton kind="album" id={album.id} name={album.title} />
          <TrackMenu
            tracks={album.tracks}
            label={album.title}
            oninfo={() => (showInfo = true)}
            ondelete={session.isAdmin && !downloads.offline ? () => (deleting = album) : undefined}
          />
        </div>
      </div>
    </header>

    {#snippet row(t: Track, i: number)}
      <li class="row">
        <button type="button" class="track" class:current={playingHere === t.id} onclick={() => player.playTracks(album!.tracks, i, `album:${album!.id}`)}>
          <span class="no num muted">{t.trackNo ?? "–"}</span>
          <span class="t">
            <span class="title">{t.title}</span>
            {#if t.artist.id !== album!.artist.id || (partlyLossless && t.lossless)}
              <span class="t-sub">
                {#if t.artist.id !== album!.artist.id}<span class="muted small t-artist">{t.artist.name}</span>{/if}
                <!-- Phones have no format column; without a tag in the header the row carries it. -->
                {#if partlyLossless && t.lossless}<span class="phone-tag"><LosslessTag /></span>{/if}
              </span>
            {/if}
          </span>
          {#if prefs.tagged(t)}
            <span class="fmt"><LosslessTag /></span>
          {:else}
            <span class="fmt muted small">{t.format.toUpperCase()}</span>
          {/if}
          <span class="num muted small len">
            {#if downloads.has(t.id)}<span class="kept"><OnDevice size={14} /></span>{/if}
            {duration(t.durationMs)}
          </span>
        </button>
        <LikeButton track={t} />
        <TrackMenu tracks={[t]} label={t.title} />
      </li>
    {/snippet}

    <div class="tracklist">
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
              <div class="dhead">
                <button type="button" class="dtoggle" aria-expanded={open} aria-controls={`discbody-${g.no}`} onclick={() => toggleDisc(g.no)}>
                  <span class="chev" class:open><Icon name="chevron" size={18} /></span>
                  <span class="dname">{m.disc({ number: String(g.no) })}</span>
                  <span class="muted small dmeta">{m.disc_meta({ count: String(g.count), minutes: String(g.minutes) })}</span>
                </button>
                <button type="button" class="dplay" title={m.disc_play({ number: String(g.no) })} aria-label={m.disc_play({ number: String(g.no) })} onclick={() => playDisc(g.start)}>
                  <Icon name="play" size={14} />
                </button>
              </div>
              <div class="dbody" class:open id={`discbody-${g.no}`}>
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
        <ol class="tracks card">
          {#each album.tracks as t, i (t.id)}
            {#if multiDisc && (i === 0 || (album.tracks[i - 1].discNo ?? 1) !== (t.discNo ?? 1))}
              <li class="disc muted">{m.disc({ number: String(t.discNo ?? 1) })}</li>
            {/if}
            {@render row(t, i)}
          {/each}
        </ol>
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

{#if showInfo && album}
  <InfoDialog title={m.album_info()} subtitle={album.title} rows={infoRows} links={infoLinks} unmatched={m.info_mb_album_unmatched()} onclose={() => (showInfo = false)} />
{/if}

{#if deleting}
  <DeleteAlbumDialog album={deleting} onclose={() => (deleting = null)} />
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

{#if squaring && album}
  <SquareCoverDialog
    albumId={album.id}
    title={album.title}
    rev={Math.max(album.coverRev, covers.rev(album.id, album.coverRev) ?? 0)}
    onclose={() => (squaring = false)}
    onchanged={(c) => {
      if (album) {
        album.coverRev = c.coverRev;
        album.hasCover = c.hasCover;
        album.coverRetouched = false; // the retouched image is replaced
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
  .edition {
    display: block;
    margin: 2px 0 4px;
  }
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
  /* The gap belongs to the text before the tag: on a line of its own the tag starts flush left. */
  .byline .num {
    margin-right: 8px;
  }
  .quality {
    display: inline-block;
    vertical-align: 1px;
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
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .upgrade {
    display: inline-grid;
    place-items: center;
  }
  .up-label {
    grid-area: 1 / 1;
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .up-label.off {
    visibility: hidden;
  }
  /* The border stays, only transparent: same size, and the fill covers the whole pill. */
  .upgrade.searching {
    background: var(--fj-tint);
    background-clip: border-box;
    border-color: transparent;
    cursor: default;
  }
  .pulse {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: currentColor;
  }
  .searching .pulse {
    animation: pulse 1.8s ease-in-out infinite;
  }
  @keyframes pulse {
    50% {
      opacity: 0.25;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .searching .pulse {
      animation: none;
    }
  }
  /* Phones: play, upgrade and the menu fit in one line. */
  @media (max-width: 440px) {
    .album-head .actions .btn {
      padding: 0 12px;
    }
  }
  @media (max-width: 385px) {
    .album-head .actions .btn {
      font-size: 14px;
    }
    .actions {
      gap: 6px;
    }
    .up-label {
      gap: 4px;
    }
    .pulse {
      width: 6px;
      height: 6px;
    }
  }
  .tracks {
    list-style: none;
    margin: 0;
    padding: 8px;
  }
  .disc {
    padding: 14px 12px 6px;
    font-size: 13px;
    font-weight: 600;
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
    --fj-lossless-fill: var(--fj-surface);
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
  .t-sub {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .t-artist {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .phone-tag {
    display: none;
  }
  .fmt {
    text-align: right;
  }
  .num.small {
    text-align: right;
  }
  /* In the free room left of the length, so nothing moves. */
  .len {
    position: relative;
  }
  .kept {
    position: absolute;
    left: 0;
    top: 50%;
    display: flex;
    transform: translateY(-50%);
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
    /* Room for play, upgrade and the menu in one line. */
    .actions .btn {
      padding: 0 15px;
    }
    .fmt {
      display: none;
    }
    .track {
      grid-template-columns: 28px minmax(0, 1fr) 48px;
    }
    .phone-tag {
      display: flex;
    }
  }
</style>
