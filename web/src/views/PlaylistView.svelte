<script lang="ts">
  // One playlist: cover, play and shuffle, the switch for suggestions, and its songs. With suggestions
  // on, fitting songs that are not in the playlist sit between its songs (one after every few songs);
  // "+" makes one a real entry at its place, "×" drops it. Suggestions are never saved by themselves.
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, ApiError, type ImportGap, type Playlist, type PlaylistDuplicate, type PlaylistEntry, type PlaylistImport, type Suggestion, type Track } from "../lib/api";
  import { duration } from "../lib/format";
  import { duplicatesOf, placedAfterRemoval } from "../lib/playlistDuplicates";
  import { blendEvery, insertGaps, interleave, playBlended, playEntries, suggestionCount, type Entry, type Placed } from "../lib/playlists";
  import { importErrorText } from "../lib/playlistImport";
  import { reasonText } from "../lib/reasons";
  import { router } from "../lib/router.svelte";
  import { session } from "../lib/session.svelte";
  import { requests } from "../lib/requests.svelte";
  import { toast } from "../lib/toast.svelte";
  import DuplicateDialog from "../components/playlists/DuplicateDialog.svelte";
  import FindDuplicatesDialog from "../components/playlists/FindDuplicatesDialog.svelte";
  import GapRow from "../components/playlists/GapRow.svelte";
  import GapSearchDialog from "../components/playlists/GapSearchDialog.svelte";
  import Icon from "../components/ui/Icon.svelte";
    import ImportSource from "../components/playlists/ImportSource.svelte";
  import MixCover from "../components/discover/MixCover.svelte";
  import Modal from "../components/ui/Modal.svelte";
  import PlaylistNameDialog from "../components/playlists/PlaylistNameDialog.svelte";
  import SuggestionRow from "../components/library/SuggestionRow.svelte";
  import TrackRow from "../components/library/TrackRow.svelte";
  import VirtualList from "../components/ui/VirtualList.svelte";
  import { downloads } from "../lib/downloads.svelte";
  import DownloadButton from "../components/library/DownloadButton.svelte";
  import OfflineNotice from "../components/ui/OfflineNotice.svelte";

  let { id }: { id: number } = $props();

  let playlist = $state<Playlist | null>(null);
  let tracks = $state<Track[]>([]);
  let status = $state<"loading" | "ok" | "missing" | "error">("loading");
  let reload = $state(0);

  let menuOpen = $state(false);
  let tip = $state<"blend" | "share" | "sync" | null>(null);
  let renaming = $state(false);
  let deleting = $state(false);
  let finding = $state(false);
  let menuRoot = $state<HTMLDivElement>();

  // The import this playlist came from (only the owner gets it), kept fresh while it works.
  let imp = $state<PlaylistImport | null>(null);
  let unlinking = $state(false);

  $effect(() => {
    reload;
    duplicate = null;
    finding = false;
    const ctrl = new AbortController();
    status = "loading";
    api
      .playlist(id, ctrl.signal)
      .then((d) => {
        const { tracks: list, ...meta } = d;
        playlist = meta;
        tracks = list;
        // Importing and its gaps need the server.
        imp = downloads.offline ? null : (meta.import ?? null);
        status = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        status = e.status === 404 ? "missing" : "error";
      });
    return () => ctrl.abort();
  });

  // --- Import ------------------------------------------------------------------------------

  // The tab is in the background: nothing is polled until it is back.
  let visible = $state(typeof document === "undefined" || document.visibilityState === "visible");

  // Matching is going on: look often. Albums on their way: look now and then, a song may have arrived.
  const pollMs = $derived(!imp || !visible ? 0 : imp.working ? 3000 : imp.counts.queued > 0 ? 30000 : 0);

  $effect(() => {
    const every = pollMs;
    if (!every) return;
    const timer = setInterval(refreshImport, every);
    return () => clearInterval(timer);
  });

  // The songs of the source that are not here yet, shown in place. Only for an import that has a playlist.
  const importId = $derived(imp?.playlistId ? imp.id : 0);
  let gaps = $state<ImportGap[]>([]);
  let wishing = $state(false);
  /** The gap whose manual search is open. */
  let searchGap = $state<ImportGap | null>(null);

  // Soon again while the lookup or a download is going on, now and then while albums wait for their turn;
  // missing, failed and not found rows stay as they are until the person does something.
  const gapPollMs = $derived.by(() => {
    if (!importId || !visible) return 0;
    let ms = imp?.working ? 3000 : 0;
    for (const g of gaps) {
      if (g.state === "matching" || g.state === "downloading" || g.state === "importing") return 3000;
      if (g.state === "wanted" || g.state === "searching" || g.state === "requested") ms = ms || 15000;
    }
    return ms;
  });

  $effect(() => {
    const every = gapPollMs;
    if (!every) return;
    const timer = setInterval(refreshGaps, every);
    return () => clearInterval(timer);
  });

  // Load the gaps when the import (or the playlist) changes; forget them when it goes away.
  $effect(() => {
    const iid = importId;
    untrack(() => {
      gaps = [];
      if (iid) refreshGaps();
    });
  });

  let gapsBusy = false;

  async function refreshGaps() {
    const iid = importId;
    if (!iid || gapsBusy) return;
    gapsBusy = true;
    try {
      const now = (await api.playlistImportGaps(iid)).items;
      if (importId !== iid) return;
      if (JSON.stringify(now) === JSON.stringify(gaps)) return;
      // A gap that is gone is a song that arrived: fetch the songs first, so the row turns into a song without a blink.
      const left = new Set(now.map((g) => g.position));
      if (gaps.some((g) => !left.has(g.position))) await refreshTracks();
      if (importId === iid) gaps = now;
    } catch {
      /* the next round tries again */
    } finally {
      gapsBusy = false;
    }
  }

  function onvisibility() {
    visible = document.visibilityState === "visible";
    if (visible) {
      refreshImport();
      refreshGaps();
    }
  }

  async function wish(g: ImportGap) {
    const rg = g.releaseGroup;
    if (!rg || wishing) return;
    wishing = true;
    try {
      await requests.submit("album", rg.mbid, rg.title);
      await refreshGaps();
    } finally {
      wishing = false;
    }
  }

  /** After a manual choice: the row changed, and a matched song may be in the playlist soon. */
  async function gapChosen() {
    searchGap = null;
    await refreshGaps();
    await refreshTracks();
    refreshImport();
  }

  /** Songs and numbers again, without the loading state. */
  async function refreshTracks() {
    try {
      const { tracks: list, ...meta } = await api.playlist(id);
      playlist = meta;
      tracks = list;
    } catch {
      /* the next round tries again */
    }
  }

  async function refreshImport() {
    const before = imp;
    if (!before) return;
    try {
      const now = (await api.playlistImport(before.id, { limit: 1 })).import;
      if (imp?.id !== before.id) return;
      imp = now;
      if (now.counts.matched !== before.counts.matched || (before.working && !now.working)) await refreshTracks();
    } catch {
      /* the next round tries again */
    }
  }

  async function changeImport(changes: { sync?: boolean; fetchMissing?: boolean }) {
    const cur = imp;
    if (!cur) return;
    imp = { ...cur, ...changes };
    try {
      imp = await api.updateImport(cur.id, changes);
    } catch (e) {
      imp = cur;
      toast.show(importErrorText(e));
    }
  }

  async function syncNow() {
    if (!imp) return;
    try {
      imp = await api.syncImport(imp.id);
      toast.show(m.pimport_now_started());
    } catch (e) {
      toast.show(importErrorText(e));
    }
  }

  // The import whose missing songs were asked for again: the button stays while that search runs, even
  // if no song counts as missing in the meantime.
  let searchedAgain = $state(0);
  const canSearchAgain = $derived(
    !!imp && (imp.counts.missing + imp.counts.notFound + imp.counts.queued > 0 || (imp.working && searchedAgain === imp.id)),
  );

  async function searchAgain() {
    if (!imp) return;
    try {
      searchedAgain = imp.id;
      imp = await api.searchImportAgain(imp.id);
      toast.show(m.pimport_search_again_started());
      await refreshGaps();
    } catch (e) {
      toast.show(importErrorText(e));
    }
  }

  async function unlink() {
    const cur = imp;
    unlinking = false;
    if (!cur) return;
    try {
      await api.forgetImport(cur.id);
      imp = null;
      toast.show(m.pimport_forgotten());
    } catch (e) {
      toast.show(importErrorText(e));
    }
  }

  // --- Suggestions -------------------------------------------------------------------------

  const level = $derived(session.user?.playlistBlend ?? 0);
  const every = $derived(blendEvery(level));
  const own = $derived(playlist?.own ?? false);
  const editable = $derived(own && !downloads.offline);
  const active = $derived(!downloads.offline && own && !!playlist?.blend && every > 0 && tracks.length > 0);
  const need = $derived(active ? suggestionCount(tracks.length, every) : 0);

  let placed = $state<Placed[]>([]);
  let dismissed: number[] = [];
  let suggestionsFailed = $state(false);
  let adding = $state<number | null>(null);
  let gen = 0;
  let loading = false;
  /** An accepted suggestion that is already in the playlist: ask before adding it. */
  let duplicate = $state<{ placed: Placed; playlistId: number; found: PlaylistDuplicate[] } | null>(null);

  // The spots for suggestions: after every `every` songs, the last one after the final songs.
  function freeSpots(songs: number): number[] {
    const spots = Array.from({ length: suggestionCount(songs, every) }, (_, j) => Math.min((j + 1) * every, songs));
    for (const p of placed) {
      const i = spots.indexOf(p.after);
      if (i >= 0) spots.splice(i, 1);
    }
    return spots;
  }

  /** Fetches suggestions until every spot has one. */
  async function fill() {
    if (!active || loading || placed.length >= need) return;
    const mine = gen;
    loading = true;
    try {
      const wanted = need - placed.length;
      const exclude = [...placed.map((p) => p.suggestion.track.id), ...dismissed].slice(-400);
      const got = await api.playlistSuggestions(id, wanted, exclude);
      if (mine !== gen) return;
      const spots = freeSpots(tracks.length);
      const next = got.slice(0, spots.length).map((suggestion, i) => ({ suggestion, after: spots[i] }));
      placed = [...placed, ...next];
      suggestionsFailed = false;
    } catch {
      if (mine === gen) suggestionsFailed = true;
    } finally {
      if (mine === gen) loading = false;
    }
  }

  // Start over when suggestions are switched on or off, their frequency changes or another playlist opens.
  $effect(() => {
    active;
    every;
    id;
    untrack(() => {
      gen++;
      loading = false;
      placed = [];
      dismissed = [];
      suggestionsFailed = false;
      if (active) fill();
    });
  });

  // Songs were added or removed: drop what no longer has a spot, then fill up.
  $effect(() => {
    need;
    untrack(() => {
      if (placed.length > need) placed = placed.slice(0, need);
      else fill();
    });
  });

  const entries = $derived<Entry[]>(insertGaps(interleave(tracks, active ? placed : []), importId ? gaps : []));

  function dismiss(s: Suggestion) {
    dismissed.push(s.track.id);
    placed = placed.filter((p) => p.suggestion !== s);
    fill();
  }

  /** Adds a suggestion to the playlist at the spot where it is shown and updates the page. */
  async function insert(pl: Playlist, p: Placed, checkDuplicates: boolean) {
    const at = Math.min(p.after, tracks.length);
    const updated = await api.addToPlaylist(pl.id, [p.suggestion.track.id], at, checkDuplicates || undefined);
    playlist = updated;
    tracks.splice(at, 0, p.suggestion.track);
    // The others keep their place between the same songs.
    placed = placed.filter((q) => q.suggestion !== p.suggestion).map((q) => (q.after > at ? { ...q, after: q.after + 1 } : q));
    toast.show(m.playlist_added_one({ name: pl.name, title: p.suggestion.track.title }));
    fill();
  }

  /** Makes a suggestion a real entry, after asking if the song is already there. */
  async function accept(p: Placed) {
    const pl = playlist;
    if (!pl || adding !== null) return;
    adding = p.suggestion.track.id;
    try {
      await insert(pl, p, true);
    } catch (e) {
      const found = duplicatesOf(e);
      if (!found) toast.show(m.playlist_failed());
      else if (pl.id === id) duplicate = { placed: p, playlistId: pl.id, found };
    } finally {
      adding = null;
    }
  }

  async function acceptAnyway() {
    const d = duplicate;
    const pl = playlist;
    if (!d || !pl || pl.id !== d.playlistId || adding !== null) return;
    adding = d.placed.suggestion.track.id;
    // The list may have changed while asking: take the spot the suggestion has now.
    const p = placed.find((q) => q.suggestion === d.placed.suggestion) ?? d.placed;
    try {
      await insert(pl, p, false);
    } catch {
      toast.show(m.playlist_failed());
    } finally {
      adding = null;
      duplicate = null;
    }
  }

  async function removeAt(index: number) {
    const pl = playlist;
    const t = tracks[index];
    if (!pl || !t) return;
    try {
      await api.removeFromPlaylist(pl.id, index, t.id);
      tracks.splice(index, 1);
      placed = placed.map((q) => (q.after > index ? { ...q, after: q.after - 1 } : q));
      playlist = { ...pl, songCount: pl.songCount - 1, durationMs: Math.max(pl.durationMs - t.durationMs, 0) };
      toast.show(m.playlist_removed());
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        toast.show(m.playlist_changed());
        reload++;
      } else toast.show(m.playlist_failed());
    }
  }

  /** The duplicates dialog removed these entries; `meta` is the playlist without them. */
  async function removedEntries(meta: Playlist, entries: PlaylistEntry[]) {
    if (meta.id !== id) return;
    const gone = new Map(entries.map((e) => [e.position, e.trackId]));
    placed = placedAfterRemoval(placed, [...gone.keys()]);
    tracks = tracks.filter((t, i) => gone.get(i) !== t.id);
    playlist = meta;
    await refreshTracks();
    await refreshGaps();
  }

  /** The list changed under the duplicates dialog: show it as it is now. */
  async function changedElsewhere() {
    await refreshTracks();
    placed = placed.map((p) => (p.after > tracks.length ? { ...p, after: tracks.length } : p));
    await refreshGaps();
  }

  async function toggleBlend() {
    const pl = playlist;
    if (!pl) return;
    const next = !pl.blend;
    playlist = { ...pl, blend: next };
    try {
      playlist = await api.updatePlaylist(pl.id, { blend: next });
    } catch {
      playlist = pl;
      toast.show(m.playlist_failed());
    }
  }

  async function togglePublic() {
    const pl = playlist;
    if (!pl) return;
    const next = !pl.public;
    playlist = { ...pl, public: next };
    try {
      playlist = await api.updatePlaylist(pl.id, { public: next });
      toast.show(next ? m.playlist_shared_on() : m.playlist_shared_off());
    } catch {
      playlist = pl;
      toast.show(m.playlist_failed());
    }
  }

  let saving = $state(false);

  /** Copies somebody else's playlist into the person's own. */
  async function saveCopy() {
    const pl = playlist;
    if (!pl || saving) return;
    saving = true;
    try {
      const copy = await api.createPlaylist(
        pl.name,
        tracks.map((t) => t.id),
      );
      toast.show(m.playlist_copy_saved({ name: copy.name }));
      router.go(`/playlists/${copy.id}`);
    } catch {
      toast.show(m.playlist_failed());
    } finally {
      saving = false;
    }
  }

  // --- Playing -----------------------------------------------------------------------------

  function play(start = 0) {
    playEntries(entries, start, id);
  }

  function shuffle() {
    playBlended(
      tracks,
      placed.map((p) => p.suggestion),
      active ? every : 0,
      true,
      id,
    );
  }

  // --- Menu --------------------------------------------------------------------------------

  async function confirmDelete() {
    try {
      await api.deletePlaylist(id);
      deleting = false;
      toast.show(m.playlist_deleted());
      router.go("/playlists");
    } catch {
      deleting = false;
      toast.show(m.playlist_failed());
    }
  }

  function onfocusout(e: FocusEvent) {
    if (menuRoot && !menuRoot.contains(e.relatedTarget as Node | null)) menuOpen = false;
  }

  function tipFocusout(e: FocusEvent) {
    const root = (e.currentTarget as HTMLElement).querySelector(".opt:has(.tip)");
    const to = e.relatedTarget as Node | null;
    if (to && !root?.contains(to)) tip = null;
  }

  function outside(e: PointerEvent) {
    if (tip && !(e.target as HTMLElement).closest(".opt")) tip = null;
  }
</script>

<svelte:window onpointerdown={outside} />
<svelte:document onvisibilitychange={onvisibility} />

{#if downloads.offline && (status === "missing" || status === "error")}
  <OfflineNotice />
{:else if status === "missing"}
  <div class="page gone">
    <h1 class="page-title">{m.playlist_gone_title()}</h1>
    <p class="muted">{m.playlist_gone_body()}</p>
    <a class="btn btn-secondary" href="/playlists">{m.playlist_to_all()}</a>
  </div>
{:else if status === "error"}
  <div class="page">
    <p class="muted">{m.load_error()}</p>
    <button type="button" class="btn btn-secondary" onclick={() => reload++}>{m.retry()}</button>
  </div>
{:else if playlist}
  <div class="page">
    <header class="head">
      <div class="art">
        <MixCover mix={playlist} size="clamp(168px, 24vw, 260px)" radius="26px" />
      </div>
      <div class="info">
        <span class="kind muted">{m.playlist_kind()}{#if !own}{" · "}{m.playlist_by({ name: playlist.owner })}{/if}{#if own && playlist.public}<span class="chip"><Icon name="people" size={14} />{m.playlist_shared_chip()}</span>{/if}</span>
        <h1 class="page-title">{playlist.name}</h1>
        <p class="muted meta num">{m.track_count({ count: String(playlist.songCount) })} · {duration(playlist.durationMs)}</p>
        {#if imp}<ImportSource {imp} />{/if}
        <div class="actions">
          <button type="button" class="btn btn-primary" disabled={entries.length === 0} onclick={() => play()}>
            <Icon name="play" size={16} />
            {m.play()}
          </button>
          <button type="button" class="btn btn-secondary" disabled={tracks.length === 0} onclick={shuffle}>
            <Icon name="shuffle" size={16} />
            {m.shuffle()}
          </button>
          {#if !own && !downloads.offline}
            <button type="button" class="btn btn-secondary" disabled={saving || tracks.length === 0} onclick={saveCopy}>
              <Icon name="plus" size={16} />
              {m.playlist_save_copy()}
            </button>
          {/if}
          <div class="icons">
          <DownloadButton kind="playlist" id={playlist.id} name={playlist.name} tint disabled={tracks.length === 0} />
          {#if editable}
            <!-- svelte-ignore a11y_no_static_element_interactions (focus tracking only) -->
            <div class="menu-root" bind:this={menuRoot} {onfocusout} onkeydown={(e) => e.key === "Escape" && (menuOpen = false)}>
              <button
                type="button"
                class="icon-btn on-tint"
                aria-label={m.playlist_menu()}
                aria-haspopup="menu"
                aria-expanded={menuOpen}
                onclick={() => (menuOpen = !menuOpen)}
              >
                <Icon name="dots" />
              </button>
              {#if menuOpen}
                <div class="menu card" role="menu">
                  <button
                    role="menuitem"
                    type="button"
                    onclick={() => {
                      menuOpen = false;
                      renaming = true;
                    }}><Icon name="pencil" />{m.playlist_rename()}</button
                  >
                  <button
                    role="menuitem"
                    type="button"
                    disabled={tracks.length < 2}
                    onclick={() => {
                      menuOpen = false;
                      finding = true;
                    }}><Icon name="copy" />{m.playlist_find_dup_menu()}</button
                  >
                  <button
                    role="menuitem"
                    type="button"
                    onclick={() => {
                      menuOpen = false;
                      deleting = true;
                    }}><Icon name="close" />{m.playlist_delete()}</button
                  >
                  {#if imp}
                    <hr />
                    {#if imp.canFetch}
                      <button role="menuitemcheckbox" aria-checked={imp.fetchMissing} type="button" onclick={() => changeImport({ fetchMissing: !imp!.fetchMissing })}>
                        <span class="tick" aria-hidden="true">{#if imp.fetchMissing}<Icon name="check" size={16} />{/if}</span>{m.pimport_menu_fetch()}
                      </button>
                    {/if}
                    {#if imp.refreshable}
                      <button
                        role="menuitem"
                        type="button"
                        disabled={imp.working}
                        onclick={() => {
                          menuOpen = false;
                          syncNow();
                        }}><Icon name="restore" />{m.pimport_menu_now()}</button
                      >
                    {/if}
                    <button
                      role="menuitem"
                      type="button"
                      onclick={() => {
                        menuOpen = false;
                        unlinking = true;
                      }}><Icon name="close" />{m.pimport_menu_forget()}</button
                    >
                  {/if}
                </div>
              {/if}
            </div>
          {/if}
          </div>
        </div>
        {#if editable}
          <!-- svelte-ignore a11y_no_static_element_interactions (focus tracking only) -->
          <div class="opts" onfocusout={tipFocusout} onkeydown={(e) => e.key === "Escape" && (tip = null)}>
            <div class="opt" data-tip-root>
              <span class="opt-icon" aria-hidden="true"><Icon name="sparkle" size={18} /></span>
              <span class="opt-title" id="blend-label">{m.playlist_blend()}</span>
              <button
                type="button"
                class="tip-btn"
                aria-label={m.playlist_more_about({ name: m.playlist_blend() })}
                aria-expanded={tip === "blend"}
                onclick={() => (tip = tip === "blend" ? null : "blend")}
              >
                <Icon name="info" size={16} />
              </button>
              <button
                type="button"
                class="switch"
                role="switch"
                aria-checked={playlist.blend && every > 0}
                aria-labelledby="blend-label"
                disabled={every === 0}
                onclick={toggleBlend}
              >
                <span class="knob"></span>
              </button>
              {#if tip === "blend"}
                <div class="tip card" role="note">
                  {#if every === 0}
                    {m.playlist_blend_off_setting()} <a href="/settings/playback">{m.playlist_blend_change()}</a>
                  {:else}
                    {m.playlist_blend_hint()}
                  {/if}
                </div>
              {/if}
            </div>
            <div class="opt" data-tip-root>
              <span class="opt-icon" aria-hidden="true"><Icon name="people" size={18} /></span>
              <span class="opt-title" id="share-label">{m.playlist_share()}</span>
              <button
                type="button"
                class="tip-btn"
                aria-label={m.playlist_more_about({ name: m.playlist_share() })}
                aria-expanded={tip === "share"}
                onclick={() => (tip = tip === "share" ? null : "share")}
              >
                <Icon name="info" size={16} />
              </button>
              <button type="button" class="switch" role="switch" aria-checked={playlist.public} aria-labelledby="share-label" onclick={togglePublic}>
                <span class="knob"></span>
              </button>
              {#if tip === "share"}
                <div class="tip card" role="note">{m.playlist_share_hint()}</div>
              {/if}
            </div>
            {#if imp?.refreshable}
              <div class="opt" data-tip-root>
                <span class="opt-icon" aria-hidden="true"><Icon name="restore" size={18} /></span>
                <span class="opt-title" id="sync-label">{m.pimport_menu_sync()}</span>
                <button
                  type="button"
                  class="tip-btn"
                  aria-label={m.playlist_more_about({ name: m.pimport_menu_sync() })}
                  aria-expanded={tip === "sync"}
                  onclick={() => (tip = tip === "sync" ? null : "sync")}
                >
                  <Icon name="info" size={16} />
                </button>
                <button type="button" class="switch" role="switch" aria-checked={imp.sync} aria-labelledby="sync-label" onclick={() => changeImport({ sync: !imp!.sync })}>
                  <span class="knob"></span>
                </button>
                {#if tip === "sync"}
                  <div class="tip card" role="note">{m.pimport_sync_hint()}</div>
                {/if}
              </div>
            {/if}
            {#if canSearchAgain && imp}
              <button type="button" class="btn btn-flat search-again" disabled={imp.working} onclick={searchAgain}>
                <Icon name="search" size={18} />
                {m.pimport_search_again()}
              </button>
            {/if}
          </div>
          {#if suggestionsFailed && active}
            <p class="muted opt-note">{m.playlist_suggestions_failed()}</p>
          {/if}
        {/if}
      </div>
    </header>

    {#if tracks.length === 0 && gaps.length === 0}
      <section class="card empty">
        <h2>{m.playlist_empty_title()}</h2>
        <p class="muted">{m.playlist_empty_body()}</p>
      </section>
    {:else}
      <VirtualList items={entries} key={(e, i) => (e.kind === "song" ? `s${e.index}:${e.track.id}` : e.kind === "gap" ? `p${e.gap.position}` : `g${e.track.id}:${i}`)} tag="ol" frame="card" class="playlist-list">
        {#snippet item(e, i)}
          {#if e.kind === "song"}
            <TrackRow track={e.track} number={e.index + 1} onplay={() => play(i)} onremove={editable ? () => removeAt(e.index) : undefined} />
          {:else if e.kind === "gap"}
            <GapRow gap={e.gap} busy={wishing} onwish={own && requests.usable ? () => wish(e.gap) : undefined} onsearch={own ? () => (searchGap = e.gap) : undefined} />
          {:else}
            {@const p = placed.find((q) => q.suggestion.track.id === e.track.id)}
            <SuggestionRow
              track={e.track}
              reason={reasonText(e.reason)}
              busy={adding !== null}
              onplay={() => play(i)}
              onadd={() => p && accept(p)}
              ondismiss={() => p && dismiss(p.suggestion)}
            />
          {/if}
        {/snippet}
      </VirtualList>
    {/if}
  </div>

  {#if unlinking && imp}
    <Modal title={m.pimport_forget_title({ provider: imp.providerName })} width={440} onclose={() => (unlinking = false)}>
      <p class="muted body">{m.pimport_forget_body()}</p>
      {#snippet footer()}
        <button type="button" class="btn btn-secondary" onclick={() => (unlinking = false)}>{m.cancel()}</button>
        <button type="button" class="btn btn-primary" onclick={unlink}>{m.pimport_forget_confirm()}</button>
      {/snippet}
    </Modal>
  {/if}

  {#if renaming}
    <PlaylistNameDialog
      {playlist}
      onclose={() => (renaming = false)}
      ondone={(p) => {
        renaming = false;
        playlist = { ...playlist!, name: p.name };
      }}
    />
  {/if}
  {#if deleting}
    <Modal title={m.playlist_delete_title({ name: playlist.name })} width={440} onclose={() => (deleting = false)}>
      <p class="muted body">{m.playlist_delete_body()}</p>
      {#snippet footer()}
        <button type="button" class="btn btn-secondary" onclick={() => (deleting = false)}>{m.cancel()}</button>
        <button type="button" class="btn btn-primary" onclick={confirmDelete}>{m.playlist_delete_confirm()}</button>
      {/snippet}
    </Modal>
  {/if}
{:else}
  <div class="page" aria-busy="true"></div>
{/if}

{#if duplicate && playlist}
  <DuplicateDialog
    name={playlist.name}
    tracks={[duplicate.placed.suggestion.track]}
    duplicates={duplicate.found}
    onclose={() => (duplicate = null)}
    onadd={acceptAnyway}
  />
{/if}

{#if finding && playlist}
  <FindDuplicatesDialog
    playlistId={playlist.id}
    name={playlist.name}
    onclose={() => (finding = false)}
    onremoved={removedEntries}
    onchanged={changedElsewhere}
  />
{/if}

{#if searchGap && importId}
  <GapSearchDialog {importId} gap={searchGap} onclose={() => (searchGap = null)} onchosen={gapChosen} />
{/if}

<style>
  .head {
    display: flex;
    gap: 32px;
    align-items: flex-end;
    margin-bottom: 20px;
    padding: 20px;
    border-radius: 32px;
    background: color-mix(in srgb, var(--fj-block) 18%, var(--fj-surface));
  }
  .info {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .kind {
    font-size: 14px;
    font-weight: 600;
  }
  .page-title {
    overflow-wrap: anywhere;
  }
  .meta {
    margin: 0;
    font-size: 15px;
  }
  .actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    align-items: center;
    margin-top: 6px;
  }
  .icons:empty {
    display: none;
  }
  .icons {
    display: flex;
    gap: 8px;
  }
  .menu-root {
    position: relative;
  }
  .menu {
    position: absolute;
    left: 0;
    top: 48px;
    min-width: 220px;
    max-width: calc(100vw - 48px);
    padding: 6px;
    display: flex;
    flex-direction: column;
    z-index: 20;
    box-shadow: 0 16px 40px -16px rgb(0 0 0 / 0.35);
  }
  /* The button is near the right edge on phones, so the menu lines up with the whole row instead. */
  @media (max-width: 640px) {
    .actions {
      position: relative;
    }
    .menu-root {
      position: static;
    }
    .menu {
      left: auto;
      right: 0;
      top: calc(100% + 4px);
    }
  }
  .menu button {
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
  .menu button:hover:not(:disabled),
  .menu button:focus-visible {
    background: var(--fj-tint);
  }
  .menu button:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .menu hr {
    width: calc(100% - 24px);
    height: 1px;
    margin: 6px 12px;
    border: 0;
    background: var(--fj-line);
  }
  .tick {
    width: 24px;
    flex-shrink: 0;
    display: inline-flex;
    justify-content: center;
  }

  .chip {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    margin-left: 8px;
    height: 24px;
    padding: 0 10px 0 8px;
    border-radius: 12px;
    background: var(--fj-alt-tint);
    color: var(--fj-text);
    font-size: 13px;
    vertical-align: middle;
  }
  .opts {
    display: flex;
    flex-wrap: wrap;
    gap: 0 22px;
    margin-top: -2px;
    color: var(--fj-muted, inherit);
  }
  .opt {
    position: relative;
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 44px;
    font-size: 14px;
    font-weight: 500;
  }
  .opt-icon {
    display: flex;
    flex-shrink: 0;
  }
  .opt-title {
    min-width: 0;
  }
  .tip-btn {
    position: relative;
    display: flex;
    align-items: center;
    justify-content: center;
    width: 24px;
    height: 24px;
    margin-left: -4px;
    padding: 0;
    border: 0;
    border-radius: 12px;
    background: transparent;
    color: inherit;
  }
  .tip-btn::after {
    content: "";
    position: absolute;
    inset: -10px -6px;
  }
  .tip-btn:hover,
  .tip-btn[aria-expanded="true"] {
    background: color-mix(in srgb, var(--fj-text) 10%, transparent);
  }
  .tip-btn:focus-visible {
    outline: 3px solid var(--fj-text);
    outline-offset: 1px;
  }
  .tip {
    position: absolute;
    left: 0;
    top: 100%;
    z-index: 20;
    width: max-content;
    max-width: min(300px, calc(100vw - 72px));
    padding: 12px 14px;
    border-radius: 16px;
    font-size: 14px;
    font-weight: 400;
    line-height: 1.4;
    color: var(--fj-text);
    box-shadow: 0 16px 40px -16px rgb(0 0 0 / 0.35);
  }
  .tip a {
    font-weight: 600;
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  /* The pill sticks out to the left, so its icon sits in the same column as those of the rows. */
  .search-again {
    align-self: flex-start;
    max-width: calc(100% + 12px);
    margin-left: -12px;
    padding: 0 16px 0 12px;
    font-size: 14px;
  }
  .opt-note {
    margin: 0;
    font-size: 14px;
  }
  .switch {
    position: relative;
    width: 32px;
    height: 20px;
    flex-shrink: 0;
    border: 0;
    border-radius: 10px;
    background: var(--fj-track);
    padding: 0;
    transition: background 0.15s;
  }
  .switch::after {
    content: "";
    position: absolute;
    inset: -12px -6px;
  }
  .switch[aria-checked="true"] {
    background: var(--fj-block);
  }
  .switch:disabled {
    opacity: 0.5;
  }
  .knob {
    position: absolute;
    top: 3px;
    left: 3px;
    width: 14px;
    height: 14px;
    border-radius: 7px;
    background: var(--fj-surface);
    box-shadow: 0 1px 3px rgb(0 0 0 / 0.3);
    transition: transform 0.15s;
  }
  .switch[aria-checked="true"] .knob {
    transform: translateX(12px);
  }
  .switch:focus-visible {
    outline: 3px solid var(--fj-text);
    outline-offset: 2px;
  }

  :global(.playlist-list) {
    list-style: none;
    margin: 0;
    padding: 12px;
  }
  .empty {
    padding: 24px 28px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .empty h2 {
    font-size: 20px;
  }
  .empty p,
  .body {
    margin: 0;
  }
  .gone {
    display: flex;
    flex-direction: column;
    gap: 12px;
    align-items: flex-start;
  }
  /* Phones: as much as possible in one line. */
  @media (max-width: 440px) {
    .head .actions {
      gap: 6px;
    }
    .head .actions .btn {
      padding: 0 12px;
    }
  }
  @media (max-width: 720px) {
    .head {
      flex-direction: column;
      align-items: stretch;
      gap: 18px;
      padding: 16px;
      border-radius: 26px;
    }
    .art {
      align-self: center;
    }
    .page-title {
      font-size: 30px;
    }
    .opts {
      flex-direction: column;
    }
    .opt {
      width: 100%;
    }
    .opt .switch {
      margin-left: auto;
    }
    :global(.playlist-list) {
      padding: 6px;
    }
  }
</style>
