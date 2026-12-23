<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, ApiError, type AcqAlbum, type AcqRequest, type Discography } from "../lib/api";
  import { number } from "../lib/format";
  import { prefs } from "../lib/prefs.svelte";
  import { requests } from "../lib/requests.svelte";
  import { session } from "../lib/session.svelte";
  import { toast } from "../lib/toast.svelte";
  import MonitorDialog from "../components/requests/MonitorDialog.svelte";
  import MusicBrainzLink from "../components/library/MusicBrainzLink.svelte";
  import NameTile from "../components/library/NameTile.svelte";
  import ReleaseCard from "../components/requests/ReleaseCard.svelte";
  import StatusChip from "../components/ui/StatusChip.svelte";
  import NotFound from "./NotFound.svelte";

  let { mbid }: { mbid: string } = $props();

  let data = $state<Discography | null>(null);
  let status = $state<"loading" | "ok" | "offline" | "missing" | "failed">("loading");
  let busy = $state(false);
  const admin = $derived(session.isAdmin);

  $effect(() => {
    const ctrl = new AbortController();
    status = "loading";
    data = null;
    api
      .acqArtist(mbid, ctrl.signal)
      .then((d) => {
        data = d;
        status = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        status = e instanceof ApiError ? (e.code === "offline" ? "offline" : e.status === 404 ? "missing" : "failed") : "failed";
      });
    requests.loadInfo();
    return () => ctrl.abort();
  });

  type TabKey = "albums" | "eps" | "singles" | "others";
  // Only non-empty groups get a tab.
  const sections = $derived(
    data
      ? ([
          { key: "albums", title: m.req_disc_albums(), items: data.groups.albums },
          { key: "eps", title: m.req_disc_eps(), items: data.groups.eps },
          { key: "singles", title: m.req_disc_singles(), items: data.groups.singles },
          { key: "others", title: m.req_disc_others(), items: data.groups.others },
        ] as { key: TabKey; title: string; items: AcqAlbum[] }[]).filter((s) => s.items.length)
      : [],
  );
  let picked = $state<TabKey | null>(null);
  $effect(() => {
    mbid;
    picked = null;
  });
  const current = $derived(sections.find((s) => s.key === picked) ?? sections[0]);

  function onTabKey(e: KeyboardEvent) {
    const i = sections.findIndex((s) => s.key === current?.key);
    let n = i;
    if (e.key === "ArrowRight") n = (i + 1) % sections.length;
    else if (e.key === "ArrowLeft") n = (i - 1 + sections.length) % sections.length;
    else if (e.key === "Home") n = 0;
    else if (e.key === "End") n = sections.length - 1;
    else return;
    e.preventDefault();
    picked = sections[n].key;
    document.getElementById(`disc-tab-${picked}`)?.focus();
  }
  const total = $derived(sections.reduce((n, s) => n + s.items.length, 0));

  function mark(a: AcqAlbum, s: "wanted" | "requested") {
    a.status = s;
    requests.loadInfo();
  }

  let asking = $state(false);
  $effect(() => {
    mbid;
    asking = false;
  });
  // Older albums the switch in the dialog would add.
  const missingOld = $derived.by(() => {
    const today = new Date().toISOString().slice(0, 10);
    return data?.groups.albums.filter((a) => a.status === "none" && a.firstReleaseDate <= today).length;
  });

  function monitored(req: AcqRequest, past: boolean) {
    if (!data) return;
    if (req.status === "approved") {
      data.artist.monitored = true;
      data.artist.monitorNew = true;
      data.artist.monitorPast = past;
    } else data.artist.requested = true;
    requests.loadInfo();
  }

  // Albums taken off the wanted list lose their mark.
  async function reload() {
    const id = mbid;
    try {
      const d = await api.acqArtist(id);
      if (id === mbid) data = d;
    } catch {
      /* the marks stay until the page is opened again */
    }
  }

  async function unmonitor() {
    if (!data || busy) return;
    busy = true;
    try {
      await api.removeMonitored(data.artist.mbid);
      data.artist.monitored = false;
      data.artist.monitorPast = false;
      await reload();
    } catch (e) {
      toast.show(requests.errorText(e));
    } finally {
      busy = false;
    }
  }

  async function togglePast() {
    if (!data || busy) return;
    busy = true;
    const on = !data.artist.monitorPast;
    const name = data.artist.name;
    try {
      await api.setMonitorPast(data.artist.mbid, on);
      data.artist.monitorPast = on;
      toast.show(on ? m.req_past_on({ name }) : m.req_past_off({ name }));
      if (!on) await reload();
    } catch (e) {
      toast.show(requests.errorText(e));
    } finally {
      busy = false;
    }
  }

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium" }));
</script>

{#if status === "missing"}
  <NotFound />
{:else}
  <div class="page">
    <a class="back muted" href="/requests">← {m.req_disc_back()}</a>

    {#if status === "offline"}
      <p class="note">{m.req_offline()}</p>
    {:else if status === "failed"}
      <p class="note">{m.req_search_failed()}</p>
    {:else if status === "loading"}
      <div aria-busy="true" aria-live="polite">
        <header class="hero" aria-hidden="true">
          <span class="sk-tile"></span>
          <div class="info"><span class="sk-line big"></span><span class="sk-line"></span></div>
        </header>
        <p class="muted">{m.req_disc_loading()}</p>
        <div class="album-grid skeleton" aria-hidden="true">
          {#each Array(8) as _, i (i)}
            <div class="sk"><span class="sk-cover"></span><span class="sk-line"></span><span class="sk-line short"></span></div>
          {/each}
        </div>
      </div>
    {:else if data}
      {@const artist = data.artist}
      <header class="hero">
        <NameTile name={artist.name} size="clamp(96px, 14vw, 160px)" />
        <div class="info">
          <h1 class="page-title">{artist.name}</h1>
          <p class="meta muted">
            {[artist.type, artist.disambiguation].filter(Boolean).join(" · ")}{#if artist.type || artist.disambiguation}<span>&nbsp;·&nbsp;</span>{/if}<MusicBrainzLink kind="artist" mbid={artist.mbid} name={artist.name} />
            {#if artist.libraryId !== null}<span>&nbsp;·&nbsp;</span><a class="lib" href={`/artists/${artist.libraryId}`}>{m.req_disc_library_link()}</a>{/if}
          </p>
          <div class="actions">
            {#if artist.monitored}
              <StatusChip tone="info" label={m.req_monitoring()} />
              {#if admin}
                <button type="button" class="btn btn-toggle" aria-pressed={artist.monitorPast} aria-label={m.req_past_aria({ name: artist.name })} disabled={busy} onclick={togglePast}>{m.req_past()}</button>
                <button type="button" class="btn btn-secondary" disabled={busy} onclick={unmonitor}>{m.req_unmonitor()}</button>
              {/if}
            {:else if artist.requested}
              <StatusChip tone="wait" label={m.req_monitor_pending()} />
            {:else}
              <button type="button" class="btn btn-primary" disabled={busy || !requests.info} onclick={() => (asking = true)}>
                {admin ? m.req_monitor() : m.req_monitor_request()}
              </button>
            {/if}
          </div>
        </div>
      </header>

      {#if data.stale}
        <p class="note">{m.req_disc_stale({ date: dateFmt.format(new Date(data.fetchedAt)) })}</p>
      {/if}

      {#if current}
        <div class="tabs" role="tablist" aria-label={m.req_disc_tabs()}>
          {#each sections as s (s.key)}
            <button
              type="button"
              role="tab"
              id={`disc-tab-${s.key}`}
              aria-selected={current.key === s.key}
              aria-controls="disc-panel"
              tabindex={current.key === s.key ? 0 : -1}
              class:active={current.key === s.key}
              onclick={() => (picked = s.key)}
              onkeydown={onTabKey}>{s.title} <span class="muted num count">{number(s.items.length, prefs.locale)}</span></button
            >
          {/each}
        </div>
        <div id="disc-panel" role="tabpanel" aria-labelledby={`disc-tab-${current.key}`}>
          <div class="album-grid">
            {#each current.items as album (album.mbid)}
              <ReleaseCard {album} online={data.online} onchange={(st) => mark(album, st)} />
            {/each}
          </div>
        </div>
      {/if}
      {#if !total}
        <p class="muted">{m.req_disc_empty()}</p>
      {/if}
    {/if}
  </div>
{/if}

{#if asking && data}
  <MonitorDialog mbid={data.artist.mbid} name={data.artist.name} missing={missingOld} onclose={() => (asking = false)} ondone={monitored} />
{/if}

<style>
  .back {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    font-size: 14px;
    font-weight: 600;
  }
  .back:hover {
    color: var(--fj-text);
  }
  .hero {
    display: flex;
    align-items: center;
    gap: 32px;
    margin: 4px 0 32px;
  }
  .hero :global(.tile) {
    font-size: clamp(32px, 5vw, 56px);
  }
  .info {
    display: flex;
    flex-direction: column;
    gap: 12px;
    min-width: 0;
  }
  .page-title {
    font-size: clamp(34px, 5vw, 56px);
    letter-spacing: -0.03em;
    line-height: 1;
    overflow-wrap: anywhere;
  }
  .meta {
    margin: 0;
    font-size: 16px;
  }
  .lib {
    font-weight: 600;
  }
  .lib:hover {
    color: var(--fj-text);
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
  }
  .note {
    background: var(--fj-tint);
    padding: 12px 16px;
    border-radius: 14px;
    font-size: 14px;
    max-width: 720px;
    margin: 0 0 24px;
  }
  .tabs {
    display: flex;
    gap: 28px;
    overflow-x: auto;
    scrollbar-width: none;
    border-bottom: 1px solid var(--fj-line);
    margin-bottom: 24px;
  }
  .tabs button {
    height: 48px;
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 0;
    background: none;
    border: 0;
    border-bottom: 3px solid transparent;
    margin-bottom: -1px;
    font: inherit;
    font-size: 16px;
    white-space: nowrap;
    color: var(--fj-muted);
    cursor: pointer;
  }
  .tabs button.active {
    color: var(--fj-text);
    font-weight: 600;
    border-bottom-color: var(--fj-text);
  }
  .count {
    font-size: 14px;
    font-weight: 500;
  }
  #disc-panel {
    margin-bottom: 40px;
  }
  .skeleton {
    pointer-events: none;
    margin-top: 16px;
  }
  .sk {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .sk-cover {
    aspect-ratio: 1;
    border-radius: var(--fj-radius-cover);
    background: var(--fj-track);
  }
  .sk-tile {
    width: clamp(96px, 14vw, 160px);
    aspect-ratio: 1;
    border-radius: 50%;
    background: var(--fj-track);
  }
  .sk-line {
    height: 14px;
    border-radius: 7px;
    background: var(--fj-track);
    display: block;
    width: 80%;
  }
  .sk-line.short {
    width: 50%;
  }
  .sk-line.big {
    height: 36px;
    width: 260px;
    max-width: 100%;
  }
  @media (max-width: 720px) {
    .hero {
      flex-direction: column;
      align-items: flex-start;
      gap: 18px;
    }
    .tabs {
      gap: 20px;
    }
  }
</style>
