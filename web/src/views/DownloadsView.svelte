<script lang="ts">
  // The library's "Downloads" tab: what is on the phone, how much room it
  // takes, and how downloading works (docs/android.md, "Offline").
  import { m } from "../lib/paraglide/messages.js";
  import { downloads, downloadState } from "../lib/downloads.svelte";
  import { fileSize, number, transferSpeed } from "../lib/format";
  import type { DownloadItem, DownloadKind } from "../lib/player/nativeBridge";
  import { prefs } from "../lib/prefs.svelte";
  import { songCache } from "../lib/songCache.svelte";
  import { qualities, streaming, type Quality } from "../lib/stream.svelte";
  import { toast } from "../lib/toast.svelte";
  import MixCover from "../components/discover/MixCover.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import Modal from "../components/ui/Modal.svelte";
  import Select from "../components/ui/Select.svelte";
  import Switch from "../components/ui/Switch.svelte";

  const size = (bytes: number) => fileSize(bytes, prefs.locale);

  const kinds: Record<DownloadKind, () => string> = {
    album: () => m.off_kind_album(),
    playlist: () => m.off_kind_playlist(),
    liked: () => m.off_kind_liked(),
    mix: () => m.off_kind_mix(),
    theme: () => m.off_kind_theme(),
  };
  const href = (i: DownloadItem) => (i.kind === "liked" ? "/library/liked" : `/${i.kind === "mix" ? "mixes" : i.kind === "theme" ? "themes" : `${i.kind}s`}/${i.id}`);
  const title = (i: DownloadItem) => (i.kind === "liked" ? m.liked_songs() : i.title);

  const qualityNames: Record<Quality, () => string> = {
    original: () => m.quality_original(),
    max: () => m.quality_max(),
    high: () => m.quality_high(),
    normal: () => m.quality_normal(),
    low: () => m.quality_low(),
  };
  // Without ffmpeg on the server there is only the file itself.
  const options = $derived((streaming.available ? qualities : (["original"] as const)).map((q) => ({ value: q as string, label: qualityNames[q]() })));

  const stateText = $derived.by(() => {
    if (downloads.status === "waiting") {
      const reason = downloads.reason;
      return reason === "wifi"
        ? m.off_state_wifi()
        : reason === "network"
          ? m.off_state_network()
          : reason === "space"
            ? m.off_state_space()
            : reason === "unauthorized"
              ? m.off_state_unauthorized()
              : m.off_state_waiting();
    }
    if (downloads.status !== "running") return "";
    const sum = (pick: (i: DownloadItem) => number) => String(downloads.items.reduce((n, i) => n + pick(i), 0));
    return m.off_state_loading({ done: sum((i) => i.done), songs: sum((i) => i.songs) });
  });

  // Moves while the number of songs stands still on a slow line.
  const transferText = $derived.by(() => {
    const now = downloads.progress;
    if (downloads.status !== "running" || !now) return "";
    if (!now.active || !now.speed) return m.off_progress_waiting();
    const amounts = { size: size(now.bytes), speed: transferSpeed(now.speed, prefs.locale) };
    return now.active === 1 ? m.off_progress_one(amounts) : m.off_progress_many({ ...amounts, songs: number(now.active, prefs.locale) });
  });

  // The sizes to choose from, and whatever else the app may report.
  const GB = 1000 ** 3; // as `fileSize` counts
  const limits = $derived(
    [...new Set([...[0, 1, 2, 5, 10, 20, 50].map((n) => n * GB), songCache.limit])]
      .sort((a, b) => a - b)
      .map((bytes) => ({ value: String(bytes), label: bytes ? size(bytes) : m.off_cache_off() })),
  );
  const usage = $derived.by(() => {
    const used = { size: size(songCache.bytes), limit: size(songCache.limit) };
    return songCache.songs === 1 ? m.off_cache_usage_one(used) : m.off_cache_usage({ ...used, songs: number(songCache.songs, prefs.locale) });
  });

  const total = $derived(downloads.bytes + songCache.bytes + downloads.others + downloads.free);
  const share = (bytes: number) => (total ? (bytes / total) * 100 : 0);

  let removing = $state<DownloadItem | null>(null);
  let confirm = $state<"all" | "others" | "cache" | null>(null);

  function remove() {
    if (removing) downloads.set(removing.kind, removing.id, false);
    removing = null;
  }

  function clear() {
    if (confirm === "all") downloads.clear();
    else if (confirm === "others") downloads.clearOthers();
    else songCache.clear();
    confirm = null;
  }

  function refresh() {
    downloads.refresh();
    toast.show(m.off_refresh_started());
  }
</script>

<div class="downloads">
  <section class="storage">
    <p class="num">
      <span class="used" class:legend={songCache.bytes > 0}>
        <strong class="downloaded">{m.off_used({ size: size(downloads.bytes) })}</strong>
        {#if songCache.bytes > 0}<span class="cached">{m.off_cache_used({ size: size(songCache.bytes) })}</span>{/if}
      </span>
      <span class="muted">{m.off_free({ size: size(downloads.free) })}</span>
    </p>
    <div class="track" aria-hidden="true">
      <span class="own" class:some={downloads.bytes > 0} style:width="{share(downloads.bytes)}%"></span>
      <span class="cache" class:some={songCache.bytes > 0} style:width="{share(songCache.bytes)}%"></span>
      <span class="others" style:width="{share(downloads.others)}%"></span>
    </div>
    {#if stateText}<p class="state" role="status">{stateText}</p>{/if}
    {#if transferText}<p class="transfer muted num">{transferText}</p>{/if}
  </section>

  {#if downloads.items.length}
    <ul class="card list" aria-label={m.off_collections()}>
      {#each downloads.items as item (`${item.kind}:${item.id}`)}
        {@const state = downloadState(item, downloads.status)}
        <li>
          <a href={href(item)}>
            <MixCover mix={item} size="56px" radius="12px" />
            <span class="what">
              <span class="name">{title(item)}</span>
              <span class="muted small num">
                {kinds[item.kind]()} · {state === "done"
                  ? m.track_count({ count: String(item.songs) })
                  : m.off_songs_progress({ done: String(item.done), songs: String(item.songs) })} · <span class="whole">{size(item.bytes)}</span>
              </span>
              {#if state === "loading"}
                <span class="progress" role="progressbar" aria-label={title(item)} aria-valuemin="0" aria-valuemax={item.songs} aria-valuenow={item.done}>
                  <span style:width="{item.songs ? (item.done / item.songs) * 100 : 0}%"></span>
                </span>
              {/if}
              {#if item.gone}<span class="gone small">{m.off_gone()}</span>{/if}
            </span>
          </a>
          <button type="button" class="remove" aria-label={m.off_remove_name({ name: title(item) })} title={m.off_remove()} onclick={() => (removing = item)}>
            <Icon name="trash" />
          </button>
          {#if item.failed > 0}
            <p class="failed small">
              <span class="num">{m.off_failed_count({ count: String(item.failed) })}</span>
              {#if !downloads.offline}
                <button type="button" onclick={() => downloads.retry()}>{m.retry()}</button>
              {/if}
            </p>
          {/if}
        </li>
      {/each}
    </ul>
  {:else}
    <section class="card pad">
      <h2>{m.off_empty_title()}</h2>
      <p class="muted">{m.off_empty_body()}</p>
    </section>
  {/if}

  {#if songCache.available}
    <section class="card pad settings">
      <div class="intro">
        <h2>{m.off_cache_title()}</h2>
        <p class="muted">{m.off_cache_body()}</p>
      </div>
      <div class="field">
        <span class="label">{m.off_cache_limit()}</span>
        <Select value={String(songCache.limit)} options={limits} label={m.off_cache_limit()} onchange={(v) => songCache.setSettings({ limit: Number(v) })} />
        {#if songCache.limit > downloads.free + songCache.bytes}
          <small class="muted">{m.off_cache_reserve()}</small>
        {/if}
        {#if songCache.limit > 0}<p class="num">{usage}</p>{/if}
      </div>
      <div class="toggle">
        <div class="text">
          <strong id="off-cache-playlists">{m.off_cache_playlists()}</strong>
          <small class="muted">{m.off_cache_playlists_hint()}</small>
        </div>
        <Switch checked={songCache.playlists} disabled={!songCache.limit} labelledby="off-cache-playlists" onchange={(on) => songCache.setSettings({ playlists: on })} />
      </div>
      <div class="toggle">
        <div class="text">
          <strong id="off-cache-mobile">{m.off_cache_mobile()}</strong>
          <small class="muted">{m.off_cache_mobile_hint()}</small>
        </div>
        <Switch checked={songCache.mobile} disabled={!songCache.limit} labelledby="off-cache-mobile" onchange={(on) => songCache.setSettings({ mobile: on })} />
      </div>
      <div class="buttons">
        <button type="button" class="btn btn-secondary" disabled={!songCache.bytes && !songCache.songs} onclick={() => (confirm = "cache")}>
          <Icon name="trash" size={16} />{m.off_cache_clear()}
        </button>
      </div>
    </section>
  {/if}

  <section class="card pad settings">
    <h2>{m.off_settings()}</h2>
    <div class="field">
      <span class="label">{m.off_quality()}</span>
      <Select value={downloads.quality} {options} label={m.off_quality()} onchange={(q) => downloads.setSettings({ quality: q as Quality })} />
      <small class="muted">{m.off_quality_hint()}</small>
    </div>
    <div class="toggle">
      <div class="text">
        <strong id="off-wifi">{m.off_wifi()}</strong>
        <small class="muted">{m.off_wifi_hint()}</small>
      </div>
      <Switch checked={downloads.wifiOnly} labelledby="off-wifi" onchange={(on) => downloads.setSettings({ wifiOnly: on })} />
    </div>
    <div class="toggle">
      <div class="text">
        <strong id="off-mode">{m.off_mode()}</strong>
        <small class="muted">{m.off_mode_hint()}</small>
      </div>
      <Switch checked={downloads.forced} labelledby="off-mode" onchange={(on) => downloads.setSettings({ offline: on })} />
    </div>
    <div class="buttons">
      <button type="button" class="btn btn-secondary" disabled={downloads.offline} onclick={refresh}>
        <Icon name="restore" size={16} />{m.off_refresh()}
      </button>
      <button type="button" class="btn btn-secondary" disabled={!downloads.items.length} onclick={() => (confirm = "all")}>
        <Icon name="trash" size={16} />{m.off_clear()}
      </button>
    </div>
    {#if downloads.others > 0}
      <div class="others-box">
        <p class="num">{m.off_others({ size: size(downloads.others) })}</p>
        <button type="button" class="btn btn-secondary" onclick={() => (confirm = "others")}>{m.off_others_remove()}</button>
      </div>
    {/if}
  </section>
</div>

{#if removing}
  <Modal title={m.off_remove_title()} width={440} onclose={() => (removing = null)}>
    <p class="muted body">{m.off_remove_body({ name: title(removing) })}</p>
    {#snippet footer()}
      <button type="button" class="btn btn-secondary" onclick={() => (removing = null)}>{m.cancel()}</button>
      <button type="button" class="btn btn-primary" onclick={remove}>{m.off_remove()}</button>
    {/snippet}
  </Modal>
{/if}

{#if confirm}
  {@const ask = {
    all: { title: m.off_clear_title(), body: m.off_clear_body(), yes: m.off_remove() },
    others: { title: m.off_others_title(), body: m.off_others_body(), yes: m.off_remove() },
    cache: { title: m.off_cache_clear_title(), body: m.off_cache_clear_body(), yes: m.off_cache_clear_confirm() },
  }[confirm]}
  <Modal title={ask.title} width={440} onclose={() => (confirm = null)}>
    <p class="muted body">{ask.body}</p>
    {#snippet footer()}
      <button type="button" class="btn btn-secondary" onclick={() => (confirm = null)}>{m.cancel()}</button>
      <button type="button" class="btn btn-primary" onclick={clear}>{ask.yes}</button>
    {/snippet}
  </Modal>
{/if}

<style>
  .downloads {
    display: flex;
    flex-direction: column;
    gap: 16px;
    max-width: 720px;
  }
  p {
    margin: 0;
  }
  .storage {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .storage > p:first-child {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 4px 16px;
  }
  .used {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 16px;
  }
  /* The dots say which part of the bar is which. */
  .legend > ::before {
    content: "";
    display: inline-block;
    width: 8px;
    height: 8px;
    margin-right: 6px;
    border-radius: 4px;
    vertical-align: 1px;
  }
  .legend .downloaded::before {
    background: var(--fj-block);
  }
  .legend .cached::before {
    background: var(--fj-muted);
  }
  .track {
    display: flex;
    height: 8px;
    border-radius: 4px;
    overflow: hidden;
    background: var(--fj-track);
  }
  /* Even a few songs on a big disk show. */
  .own.some,
  .cache.some {
    min-width: 6px;
  }
  .own {
    background: var(--fj-block);
  }
  .cache {
    background: var(--fj-muted);
  }
  .others {
    background: var(--fj-alt);
  }
  .state {
    font-weight: 600;
  }
  /* Belongs to the line above. */
  .transfer {
    margin-top: -6px;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 6px;
  }
  .list li {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: 0 4px;
  }
  .list a {
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    padding: 8px;
    border-radius: 16px;
  }
  .list a:hover {
    background: var(--fj-bg);
  }
  .what {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .name {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .small {
    font-size: 13px;
  }
  .whole {
    white-space: nowrap;
  }
  .progress {
    display: block;
    height: 4px;
    margin-top: 4px;
    border-radius: 2px;
    background: var(--fj-track);
    overflow: hidden;
  }
  .progress span {
    display: block;
    height: 100%;
    background: var(--fj-text);
  }
  .gone {
    align-self: flex-start;
    padding: 1px 10px;
    border-radius: 10px;
    background: var(--fj-alt-tint);
    font-weight: 600;
  }
  .remove {
    width: 44px;
    height: 44px;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 0;
  }
  .remove:hover {
    background: var(--fj-bg);
    color: var(--fj-text);
  }
  /* Below the text, in line with it. */
  .failed {
    grid-column: 1 / -1;
    display: flex;
    align-items: center;
    gap: 12px;
    padding-left: 76px;
    margin: -12px 0 -6px;
    font-weight: 600;
  }
  .failed button {
    min-height: 44px;
    padding: 0;
    border: 0;
    background: transparent;
    font-size: 13px;
    font-weight: 700;
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .pad {
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  h2 {
    font-size: 20px;
  }
  .settings {
    gap: 18px;
  }
  .intro {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .label {
    font-weight: 700;
  }
  .toggle {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .others-box {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 10px;
    padding: 14px 16px;
    border-radius: 18px;
    background: var(--fj-alt-tint);
  }
  .body {
    margin: 0;
  }
  @media (max-width: 720px) {
    .pad {
      padding: 16px;
    }
    .buttons .btn {
      width: 100%;
    }
  }
</style>
