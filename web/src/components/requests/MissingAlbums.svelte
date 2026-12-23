<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type AcqAlbum, type AcqRequest, type Discography } from "../../lib/api";
  import { requests } from "../../lib/requests.svelte";
  import { session } from "../../lib/session.svelte";
  import { toast } from "../../lib/toast.svelte";
  import MonitorDialog from "./MonitorDialog.svelte";
  import ReleaseCard from "./ReleaseCard.svelte";
  import StatusChip from "../ui/StatusChip.svelte";

  // The "missing from your library" part of an artist page. It loads on its
  // own after the page is up, because MusicBrainz can take a few seconds the
  // first time; the page itself never waits for it.
  let { artistId, name }: { artistId: number; name: string } = $props();

  const LIMIT = 12;

  let data = $state<Discography | null>(null);
  let status = $state<"loading" | "ok" | "unavailable" | "offline" | "failed">("loading");
  let busy = $state(false);
  const admin = $derived(session.isAdmin);

  function load(signal?: AbortSignal) {
    status = "loading";
    api
      .missingAlbums(artistId, signal)
      .then((r) => {
        if (!r.available) {
          status = "unavailable";
          return;
        }
        data = r;
        status = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        status = e instanceof ApiError && e.code === "offline" ? "offline" : "failed";
      });
  }

  $effect(() => {
    artistId;
    data = null;
    const ctrl = new AbortController();
    load(ctrl.signal);
    requests.loadInfo();
    return () => ctrl.abort();
  });

  // Albums first, then EPs; singles and the rest live on the full page.
  const missing = $derived(data ? [...data.groups.albums, ...data.groups.eps] : []);
  const shown = $derived(missing.slice(0, LIMIT));

  function mark(a: AcqAlbum, s: "wanted" | "requested") {
    a.status = s;
    requests.loadInfo();
  }

  let asking = $state(false);
  $effect(() => {
    artistId;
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
      data.artist.monitorPast = past;
    } else data.artist.requested = true;
    requests.loadInfo();
  }

  // Albums taken off the wanted list lose their mark.
  async function reload() {
    const id = artistId;
    try {
      const r = await api.missingAlbums(id);
      if (id === artistId && r.available) data = r;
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
    const artist = data.artist.name || name;
    try {
      await api.setMonitorPast(data.artist.mbid, on);
      data.artist.monitorPast = on;
      toast.show(on ? m.req_past_on({ name: artist }) : m.req_past_off({ name: artist }));
      if (!on) await reload();
    } catch (e) {
      toast.show(requests.errorText(e));
    } finally {
      busy = false;
    }
  }
</script>

{#if status !== "unavailable"}
  <section aria-labelledby="missing-title" aria-busy={status === "loading"}>
    <div class="head">
      <h2 class="section-title" id="missing-title">
        {m.req_missing_title()}
        {#if status === "ok" && missing.length}<span class="muted num count">{missing.length}</span>{/if}
      </h2>
      {#if status === "ok" && data}
        <div class="actions">
          {#if data.artist.monitored}
            <StatusChip tone="info" label={m.req_monitoring()} />
            {#if admin}
              <button type="button" class="btn btn-toggle" aria-pressed={data.artist.monitorPast} aria-label={m.req_past_aria({ name: data.artist.name || name })} disabled={busy} onclick={togglePast}>{m.req_past()}</button>
              <button type="button" class="btn btn-quiet" disabled={busy} onclick={unmonitor}>{m.req_unmonitor()}</button>
            {/if}
          {:else if data.artist.requested}
            <StatusChip tone="wait" label={m.req_monitor_pending()} />
          {:else}
            <button type="button" class="btn btn-secondary" disabled={busy || !requests.info} onclick={() => (asking = true)}>
              {admin ? m.req_monitor() : m.req_monitor_request()}
            </button>
          {/if}
        </div>
      {/if}
    </div>

    {#if status === "loading"}
      <div class="album-grid" role="status" aria-label={m.req_missing_loading()}>
        {#each Array(6) as _, i (i)}
          <div class="sk" aria-hidden="true"><span class="sk-cover"></span><span class="sk-line"></span><span class="sk-line short"></span></div>
        {/each}
      </div>
    {:else if status === "offline"}
      <p class="muted">{m.req_missing_offline()}</p>
    {:else if status === "failed"}
      <p class="muted">
        {m.req_missing_failed()}
        <button type="button" class="btn btn-secondary" onclick={() => load()}>{m.retry()}</button>
      </p>
    {:else if data}
      {#if shown.length}
        <div class="album-grid">
          {#each shown as album (album.mbid)}
            <ReleaseCard {album} online={data.online} onchange={(s) => mark(album, s)} />
          {/each}
        </div>
      {:else}
        <p class="muted">{m.req_missing_none()}</p>
      {/if}
      <p class="more">
        <a class="btn btn-secondary" href={`/requests/artist/${data.artist.mbid}`}>{m.req_missing_all()}</a>
      </p>
    {/if}
  </section>
{/if}

{#if asking && data}
  <MonitorDialog mbid={data.artist.mbid} name={data.artist.name || name} missing={missingOld} onclose={() => (asking = false)} ondone={monitored} />
{/if}

<style>
  section {
    margin-bottom: 40px;
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 12px;
    margin-bottom: 16px;
  }
  .head .section-title {
    margin: 0;
  }
  .count {
    font-size: 16px;
    font-weight: 500;
    margin-left: 6px;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
  }
  .muted {
    margin: 0;
  }
  .more {
    margin: 20px 0 0;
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
  .sk-line {
    display: block;
    height: 14px;
    width: 80%;
    border-radius: 7px;
    background: var(--fj-track);
  }
  .sk-line.short {
    width: 50%;
  }
</style>
