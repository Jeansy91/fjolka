<script lang="ts">
  // Administration → Library: scan, metadata, covers and discovery.
  import { api, COVER_MAX_SIZES, type ArtworkSettings, type CoverPreference, type DiscoverySettings, type DiscoveryStatus, type MetadataStatus, type ScanStatus, type Stats } from "../lib/api";
  import { number } from "../lib/format";
  import { m } from "../lib/paraglide/messages.js";
  import { prefs } from "../lib/prefs.svelte";
  import { toast } from "../lib/toast.svelte";
  import RetouchCard from "./RetouchCard.svelte";
  import ArtistFilesSection from "./ArtistFilesSection.svelte";
  import Select from "./Select.svelte";

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));

  // Library (admin)
  let scan = $state<ScanStatus | null>(null);
  let stats = $state<Stats | null>(null);
  let meta = $state<MetadataStatus | null>(null);
  let disc = $state<DiscoveryStatus | null>(null);
  $effect(() => {
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    let wasRunning = false;
    const poll = async () => {
      try {
        scan = await api.scanStatus();
        if (!stats || (wasRunning && !scan.running)) stats = await api.stats();
        wasRunning = scan.running;
      } catch {
        /* ignore */
      }
      try {
        meta = await api.metadataStatus();
      } catch {
        /* ignore */
      }
      try {
        disc = await api.discoveryStatus();
      } catch {
        /* ignore */
      }
      if (!stopped) timer = setTimeout(poll, scan?.running || meta?.running || meta?.artwork?.running || meta?.artwork?.shrink?.running || meta?.artistInfo?.running || disc?.running ? 1000 : 10000);
    };
    poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });
  async function startScan() {
    await api.startScan().catch(() => {});
    scan = await api.scanStatus();
  }

  async function startMatching(retryUnmatched: boolean) {
    await api.startMatching(retryUnmatched).catch(() => {});
    meta = await api.metadataStatus().catch(() => meta);
  }
  let artSettings = $state<ArtworkSettings | null>(null);
  $effect(() => {
    api.artworkSettings().then((a) => (artSettings = a)).catch(() => {});
  });
  // The cover check's minimum resolution, to warn when the size limit is below it.
  let coverCheckMin = $state(0);
  $effect(() => {
    api.coverCheckStatus().then((c) => (coverCheckMin = c.settings.minSize)).catch(() => {});
  });
  async function setMaxSize(value: string) {
    const v = Number(value);
    try {
      artSettings = await api.setArtworkMaxSize(v);
      toast.show(m.saved());
    } catch {
      toast.show(m.error_generic());
    }
  }
  async function shrinkCovers() {
    try {
      await api.shrinkArtwork();
      shrinkWasRunning = true;
    } catch {
      toast.show(m.cover_shrink_failed());
    }
    meta = await api.metadataStatus().catch(() => meta);
  }
  // Tell the admin when a shrink pass that was running has finished.
  let shrinkWasRunning = false;
  $effect(() => {
    const sh = meta?.artwork?.shrink;
    if (!sh) return;
    if (sh.running) shrinkWasRunning = true;
    else if (shrinkWasRunning) {
      shrinkWasRunning = false;
      toast.show(sh.error ? m.cover_shrink_failed() : sh.shrunk > 0 ? m.cover_shrink_done({ count: number(sh.albums, prefs.locale) }) : m.cover_shrink_none());
    }
  });
  const coverPrefs: CoverPreference[] = ["clean", "fill", "local"];
  const coverPrefText: Record<CoverPreference, () => [string, string]> = {
    clean: () => [m.cover_pref_clean(), m.cover_pref_clean_hint()],
    fill: () => [m.cover_pref_fill(), m.cover_pref_fill_hint()],
    local: () => [m.cover_pref_local(), m.cover_pref_local_hint()],
  };
  async function setCoverPreference(p: CoverPreference) {
    if (artSettings?.preference === p) return;
    artSettings = await api.setArtworkPreference(p).catch(() => artSettings);
    meta = await api.metadataStatus().catch(() => meta);
  }
  async function startArtwork() {
    await api.startArtwork().catch(() => {});
    meta = await api.metadataStatus().catch(() => meta);
  }
  async function startDiscovery() {
    await api.startDiscovery().catch(() => {});
    disc = await api.discoveryStatus().catch(() => disc);
  }
  let discSettings = $state<DiscoverySettings | null>(null);
  let lastfmKey = $state("");
  let keyMsg = $state("");
  $effect(() => {
    api.discoverySettings().then((d) => (discSettings = d)).catch(() => {});
  });
  async function saveLastfmKey(e: SubmitEvent, remove = false) {
    e.preventDefault();
    if (!remove && !lastfmKey.trim()) return;
    try {
      discSettings = await api.setLastfmKey(remove ? "" : lastfmKey.trim());
      keyMsg = remove ? m.discovery_key_removed() : m.discovery_key_saved();
      lastfmKey = "";
      disc = await api.discoveryStatus().catch(() => disc);
    } catch {
      keyMsg = m.discovery_key_error();
    }
  }
  const albumPercent = $derived(meta && meta.albums.total > 0 ? Math.round((meta.albums.matched / meta.albums.total) * 100) : 0);
</script>

<div class="form-cards">
  <section class="card">
    <h2>{m.library_section()}</h2>
    {#if stats}
      <div class="stats">
        <div><strong class="num">{number(stats.artists, prefs.locale)}</strong><span class="muted">{m.library_artists()}</span></div>
        <div><strong class="num">{number(stats.albums, prefs.locale)}</strong><span class="muted">{m.library_albums()}</span></div>
        <div><strong class="num">{number(stats.tracks, prefs.locale)}</strong><span class="muted">{m.search_tracks()}</span></div>
      </div>
    {/if}
    <p class="muted">
      {#if scan?.finishedAt}
        {m.scan_last({
          date: dateFmt.format(new Date(scan.finishedAt)),
          added: String(scan.added),
          updated: String(scan.updated),
          removed: String(scan.removed),
        })}
      {:else if !scan?.running}
        {m.scan_never()}
      {/if}
    </p>
    {#if scan?.error}<p class="note">{scan.error}</p>{/if}
    <p class="muted">{m.scan_hint()}</p>
    <div class="row">
      <button type="button" class="btn btn-primary" disabled={scan?.running} onclick={startScan}>
        {scan?.running ? m.scan_running({ seen: String(scan.seen) }) : m.scan_now()}
      </button>
    </div>
  </section>
  <section class="card">
    <h2>{m.metadata_section()}</h2>
    {#if meta}
      <div class="progress" role="progressbar" aria-label={m.metadata_progress()} aria-valuemin={0} aria-valuemax={100} aria-valuenow={albumPercent}>
        <span style:width={`${albumPercent}%`}></span>
      </div>
      <p class="num">
        <strong>{m.metadata_albums_matched({ matched: number(meta.albums.matched, prefs.locale), total: number(meta.albums.total, prefs.locale) })}</strong>
        <span class="muted"> · {m.metadata_artists_matched({ matched: number(meta.artists.matched, prefs.locale), total: number(meta.artists.total, prefs.locale) })}</span>
      </p>
      {#if meta.artistInfo && meta.artistInfo.artists.eligible > 0}
        {@const info = meta.artistInfo}
        <p class="muted num" role={info.running ? "status" : undefined}>
          {#if info.running}
            {m.artistinfo_running({ done: number(info.processed, prefs.locale), total: number(info.queued, prefs.locale) })}
          {:else}
            {m.artistinfo_stats({ bios: number(info.artists.withBio, prefs.locale), total: number(info.artists.eligible, prefs.locale), images: number(info.artists.withImage, prefs.locale) })}
          {/if}
        </p>
        {#if info.error}<p class="note">{info.error}</p>{/if}
      {/if}
      {#if meta.albums.unmatched + meta.artists.unmatched > 0}
        <p class="muted num">{m.metadata_unmatched({ count: number(meta.albums.unmatched + meta.artists.unmatched, prefs.locale) })}</p>
      {/if}
      {#if meta.running}
        <p class="muted num" role="status">
          {m.metadata_running({ done: number(meta.processed, prefs.locale), total: number(meta.queued, prefs.locale) })}
          {#if meta.current}<br />{m.metadata_current({ name: meta.current })}{/if}
        </p>
      {:else if meta.finishedAt}
        <p class="muted">{m.metadata_last({ date: dateFmt.format(new Date(meta.finishedAt)) })}</p>
      {/if}
      {#if meta.error}<p class="note">{meta.error}</p>{/if}
      <p class="muted">{m.metadata_hint()}</p>
      {#if !meta.online}<p class="note">{m.metadata_offline()}</p>{/if}
      <div class="row">
        <button type="button" class="btn btn-primary" disabled={meta.running || !meta.online} onclick={() => startMatching(false)}>
          {m.metadata_run()}
        </button>
        {#if meta.albums.unmatched + meta.artists.unmatched > 0}
          <button type="button" class="btn btn-quiet" disabled={meta.running || !meta.online} onclick={() => startMatching(true)}>
            {m.metadata_retry()}
          </button>
        {/if}
      </div>
    {/if}
  </section>
  <ArtistFilesSection />
  <section class="card">
    <h2>{m.cover_section()}</h2>
    {#if artSettings}
      <fieldset>
        <legend>{m.cover_pref_label()}</legend>
        <div class="choices">
          {#each coverPrefs as p (p)}
            <button type="button" class="choice" aria-pressed={artSettings.preference === p} onclick={() => setCoverPreference(p)}>
              {coverPrefText[p]()[0]}
            </button>
          {/each}
        </div>
        <small class="muted">{coverPrefText[artSettings.preference]()[1]}</small>
      </fieldset>
      <label class="maxsize">
        <span>{m.cover_max_size_label()}</span>
        <Select
          value={String(artSettings.maxSize)}
          onchange={setMaxSize}
          label={m.cover_max_size_label()}
          options={COVER_MAX_SIZES.map((px) => ({
            value: String(px),
            label: px === 0 ? m.cover_max_size_original() : m.cover_max_size_px({ px: number(px, prefs.locale) }),
          }))}
        />
        <small class="muted">{m.cover_max_size_hint()}</small>
      </label>
      {#if artSettings.maxSize > 0 && coverCheckMin > artSettings.maxSize}
        <p class="muted">{m.cover_max_size_warn({ min: number(coverCheckMin, prefs.locale) })}</p>
      {/if}
      {#if meta?.artwork?.shrink?.running}
        <p class="muted num" role="status">{m.cover_shrink_running({ done: number(meta.artwork.shrink.processed, prefs.locale), total: number(meta.artwork.shrink.total, prefs.locale) })}</p>
      {/if}
      <div class="row">
        <button type="button" class="btn btn-quiet shrinkbtn" disabled={artSettings.maxSize === 0 || meta?.artwork?.shrink?.running} onclick={shrinkCovers}>
          {m.cover_shrink_run()}
        </button>
      </div>
      <p class="muted">{artSettings.fanart ? m.cover_fanart_on() : m.cover_fanart_off()}</p>
      {#if meta?.artwork}
        {@const art = meta.artwork}
        {#if art.albums.eligible > 0}
          <p class="num">
            <strong>{m.cover_stats({ online: number(art.albums.online, prefs.locale), total: number(art.albums.eligible, prefs.locale), clean: number(art.albums.clean, prefs.locale) })}</strong>
          </p>
        {/if}
        {#if art.running}
          <p class="muted num" role="status">
            {m.cover_running({ done: number(art.processed, prefs.locale), total: number(art.queued, prefs.locale) })}
            {#if art.current}<br />{m.metadata_current({ name: art.current })}{/if}
          </p>
        {:else}
          {#if art.albums.pending > 0}<p class="muted num">{m.cover_pending({ count: number(art.albums.pending, prefs.locale) })}</p>{/if}
          {#if art.finishedAt}<p class="muted">{m.cover_last({ date: dateFmt.format(new Date(art.finishedAt)) })}</p>{/if}
        {/if}
        {#if art.error}<p class="note">{art.error}</p>{/if}
      {/if}
      <p class="muted">{m.cover_hint()}</p>
      {#if !artSettings.online}<p class="note">{m.metadata_offline()}</p>{/if}
      <div class="row">
        <button type="button" class="btn btn-primary" disabled={!artSettings.online || meta?.artwork?.running || artSettings.preference === "local"} onclick={startArtwork}>
          {m.cover_run()}
        </button>
      </div>
    {/if}
  </section>
  <section class="card">
    <h2>{m.discovery_section()}</h2>
    {#if disc}
      {@const c = disc.counts}
      <div class="progress" role="progressbar" aria-label={m.discovery_section()} aria-valuemin={0} aria-valuemax={100} aria-valuenow={c.artistsTotal > 0 ? Math.round((c.artistsChecked / c.artistsTotal) * 100) : 0}>
        <span style:width={`${c.artistsTotal > 0 ? Math.round((c.artistsChecked / c.artistsTotal) * 100) : 0}%`}></span>
      </div>
      <p class="num">
        <strong>{m.discovery_stats({ checked: number(c.artistsChecked, prefs.locale), total: number(c.artistsTotal, prefs.locale) })}</strong>
        <span class="muted"> · {discSettings?.lastfm ?? disc.lastfm ? m.discovery_lastfm_on() : m.discovery_lastfm_off()}</span>
      </p>
      <p class="muted num">{m.discovery_edges({ artists: number(c.artistEdges, prefs.locale), tracks: number(c.trackEdges, prefs.locale), popular: number(c.popularTracks, prefs.locale) })}</p>
      {#if disc.running}
        <p class="muted num" role="status">
          {m.discovery_running({ done: number(disc.processed, prefs.locale), total: number(disc.queued, prefs.locale) })}
          {#if disc.current}<br />{m.metadata_current({ name: disc.current })}{/if}
        </p>
      {:else if disc.finishedAt}
        <p class="muted">{m.discovery_last({ date: dateFmt.format(new Date(disc.finishedAt)) })}</p>
      {/if}
      {#if disc.error}<p class="note">{disc.error}</p>{/if}
      <p class="muted">{m.discovery_hint()}</p>
      {#if !disc.online}<p class="note">{m.discovery_offline()}</p>{/if}
      <div class="row">
        <button type="button" class="btn btn-primary" disabled={disc.running} onclick={startDiscovery}>{m.discovery_run()}</button>
      </div>
      <form onsubmit={saveLastfmKey}>
        <label>
          <span>{m.discovery_lastfm_label()}</span>
          <input
            bind:value={lastfmKey}
            type="password"
            autocomplete="off"
            autocapitalize="none"
            spellcheck="false"
            maxlength="128"
            placeholder={discSettings?.lastfm ? m.discovery_lastfm_placeholder_set() : m.discovery_lastfm_placeholder()}
          />
          <small class="muted">{m.discovery_lastfm_hint()}</small>
        </label>
        <div class="row">
          <button type="submit" class="btn btn-secondary" disabled={!lastfmKey.trim()}>{m.save()}</button>
          {#if discSettings?.lastfm}
            <button type="button" class="btn btn-quiet" onclick={(e) => saveLastfmKey(e as unknown as SubmitEvent, true)}>{m.discovery_key_remove()}</button>
          {/if}
          {#if keyMsg}<span class="muted" role="status">{keyMsg}</span>{/if}
        </div>
      </form>
    {/if}
  </section>
</div>
<RetouchCard />

<style>
  .maxsize {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
    align-items: flex-start;
  }
  .btn.shrinkbtn {
    background: var(--fj-bg);
  }
  .maxsize :global(.fj-select) {
    width: 160px;
  }
  .progress {
    height: 8px;
    border-radius: 4px;
    background: var(--fj-track);
    overflow: hidden;
  }
  .progress span {
    display: block;
    height: 100%;
    border-radius: 4px;
    background: var(--fj-block);
    transition: width 0.4s ease;
  }
  .stats {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 12px;
  }
  .stats div {
    background: var(--fj-bg);
    border-radius: 18px;
    padding: 16px 18px;
    display: flex;
    flex-direction: column;
  }
  .stats strong {
    font-size: 28px;
    letter-spacing: -0.02em;
  }
</style>
