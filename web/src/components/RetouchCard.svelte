<script lang="ts">
  // Administration card "Parental Advisory logos": explains the retouch fallback,
  // shows the service state, starts the library check and lists the proposals
  // waiting for review (paged). Nothing is applied except by the buttons here
  // or in the dialog.
  import { m } from "../lib/paraglide/messages.js";
  import { api, coverUrl, type RetouchProposal, type RetouchStatus } from "../lib/api";
  import { covers } from "../lib/covers.svelte";
  import { number } from "../lib/format";
  import { prefs } from "../lib/prefs.svelte";
  import { retouch } from "../lib/retouch.svelte";
  import { toast } from "../lib/toast.svelte";
  import GuideWizard, { type Step } from "./GuideWizard.svelte";
  import LoadMore from "./LoadMore.svelte";
  import RetouchDialog from "./RetouchDialog.svelte";

  const PAGE = 24;

  let status = $state<RetouchStatus | null>(null);
  let items = $state<RetouchProposal[]>([]);
  let total = $state(0);
  let loading = $state(false);
  let loadFailed = $state(false);
  let ended = $state(false);
  let reviewing = $state<RetouchProposal | null>(null);
  let busyId = $state<number | null>(null);
  let guide = $state(false);
  // Setting up the service happens outside Fjolka (compose file), so a step by step guide.
  const guideSteps = $derived<Step[]>([
    { title: m.retouch_g1_title(), text: m.retouch_g1_text(), hint: m.retouch_g1_hint() },
    { title: m.retouch_g2_title(), text: m.retouch_g2_text(), hint: m.retouch_g2_hint() },
    { title: m.retouch_g3_title(), text: m.retouch_g3_text(), hint: m.retouch_g3_hint() },
    {
      title: m.retouch_g4_title(),
      text: m.retouch_g4_text(),
      link: { href: "https://github.com/Jeansy91/fjolka/blob/main/docs/retouch.md", label: m.retouch_g4_link() },
    },
  ]);
  // Bumped to drop answers of an older list request.
  let generation = 0;

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));

  // Poll the status: fast while the check runs, slowly otherwise.
  $effect(() => {
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    let wasRunning = false;
    const poll = async () => {
      try {
        const s = await api.retouchStatus();
        status = s;
        retouch.status = s;
        if (s.enabled && wasRunning && !s.running) reload();
        wasRunning = s.running;
      } catch {
        /* ignore */
      }
      if (!stopped) timer = setTimeout(poll, status?.running ? 1500 : 10000);
    };
    poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  // Load the first page once the service turns out to be configured.
  let started = false;
  $effect(() => {
    if (status?.enabled && !started) {
      started = true;
      reload();
    }
  });

  function reload() {
    generation++;
    items = [];
    total = 0;
    ended = false;
    loadFailed = false;
    loading = false;
    more();
  }

  async function more() {
    if (loading || ended) return;
    loading = true;
    const gen = generation;
    try {
      const page = await api.retouchProposals(items.length, PAGE);
      if (gen !== generation) return;
      items = [...items, ...page.items];
      total = page.total;
      ended = page.items.length < PAGE || items.length >= page.total;
    } catch {
      if (gen === generation) {
        loadFailed = true;
        ended = true;
      }
    } finally {
      if (gen === generation) loading = false;
    }
  }

  function dropped(albumId: number) {
    items = items.filter((p) => p.albumId !== albumId);
    total = Math.max(0, total - 1);
    api.retouchStatus().then((s) => (status = retouch.status = s)).catch(() => {});
  }

  async function apply(p: RetouchProposal) {
    if (busyId !== null) return;
    busyId = p.albumId;
    try {
      const done = await api.retouchAccept(p.albumId);
      covers.set(p.albumId, done.rev);
      toast.show(m.retouch_applied());
      dropped(p.albumId);
    } catch {
      toast.show(m.retouch_err_generic());
    } finally {
      busyId = null;
    }
  }

  async function discard(p: RetouchProposal) {
    if (busyId !== null) return;
    busyId = p.albumId;
    try {
      await api.retouchReject(p.albumId);
      toast.show(m.retouch_discarded());
      dropped(p.albumId);
    } catch {
      toast.show(m.retouch_err_generic());
    } finally {
      busyId = null;
    }
  }

  async function run() {
    await api.startRetouch().catch(() => {});
    status = await api.retouchStatus().catch(() => status);
  }

  const serviceText = $derived(status?.available ? m.retouch_service_ok() : m.retouch_service_down());
</script>

<section class="card">
  <h2>{m.retouch_section()}</h2>
  {#if !status}
    <p class="muted" role="status">{m.retouch_loading()}</p>
  {:else}
    <p class="muted">{m.retouch_intro()}</p>
    {#if !status.enabled}
      <p class="note">{m.retouch_off_hint()}</p>
      <div class="row">
        <button type="button" class="btn btn-secondary" onclick={() => (guide = true)}>{m.retouch_guide_open()}</button>
      </div>
    {:else}
      <p class="muted" role="status">
        <span class="dot" class:on={status.available} aria-hidden="true"></span>
        {serviceText}
      </p>
      <p class="num">
        <strong>{m.retouch_stats({ ready: number(status.counts.ready, prefs.locale), accepted: number(status.counts.accepted, prefs.locale), none: number(status.counts.none, prefs.locale) })}</strong>
      </p>
      {#if status.running}
        {@const pr = status.progress}
        <div class="progress" role="progressbar" aria-label={m.retouch_section()} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pr.queued ? Math.round((pr.processed / pr.queued) * 100) : 0}>
          <span style:width={`${pr.queued ? Math.min(100, (pr.processed / pr.queued) * 100) : 0}%`}></span>
        </div>
        <p class="muted num" role="status">
          {m.retouch_running({ done: number(pr.processed, prefs.locale), total: number(pr.queued, prefs.locale) })}
          {#if pr.current}<br />{pr.current}{/if}
        </p>
      {:else}
        {#if status.counts.pending > 0}<p class="muted num">{m.retouch_pending({ count: number(status.counts.pending, prefs.locale) })}</p>{/if}
        {#if status.progress.finishedAt}<p class="muted">{m.retouch_last({ date: dateFmt.format(new Date(status.progress.finishedAt)) })}</p>{/if}
      {/if}
      {#if status.progress.error}<p class="note">{status.progress.error}</p>{/if}
      <p class="muted">{m.retouch_scan_hint()}</p>
      <div class="row">
        <button type="button" class="btn btn-primary" disabled={status.running || !status.available} onclick={run}>{m.retouch_run()}</button>
      </div>

      <h3>{m.retouch_review()}</h3>
      {#if loadFailed && items.length === 0}
        <p class="note" role="alert">{m.retouch_load_failed()}</p>
      {:else if items.length === 0 && !loading}
        <p class="muted">{m.retouch_review_empty()}</p>
      {/if}
      <ul class="list">
        {#each items as p (p.albumId)}
          <li>
            <button type="button" class="pair" aria-label={m.retouch_review_open({ title: p.title, artist: p.artist })} onclick={() => (reviewing = p)}>
              <span class="thumb">
                <img src={coverUrl(p.albumId, 128, p.rev)} alt="" loading="lazy" decoding="async" />
                <span class="cap">{m.retouch_before()}</span>
              </span>
              <span class="thumb">
                <img src={`${p.imageUrl}&size=128`} alt="" loading="lazy" decoding="async" />
                <span class="cap">{m.retouch_after()}</span>
              </span>
            </button>
            <span class="who">
              <a href={`/albums/${p.albumId}`}><strong>{p.title}</strong></a>
              <span class="muted">{p.artist}</span>
            </span>
            <span class="acts">
              <button type="button" class="btn btn-primary" disabled={busyId !== null} onclick={() => apply(p)}>{m.retouch_apply()}</button>
              <button type="button" class="btn btn-secondary" disabled={busyId !== null} onclick={() => (reviewing = p)}>{m.retouch_edit()}</button>
              <button type="button" class="btn btn-quiet" disabled={busyId !== null} onclick={() => discard(p)}>{m.retouch_discard()}</button>
            </span>
          </li>
        {/each}
      </ul>
      {#if !ended}<LoadMore onvisible={more} />{/if}
      {#if total > items.length}
        <p class="muted num small">{m.retouch_more({ shown: number(items.length, prefs.locale), total: number(total, prefs.locale) })}</p>
      {/if}
    {/if}
  {/if}
</section>

{#if guide}
  <GuideWizard title={m.retouch_guide_title()} steps={guideSteps} onclose={() => (guide = false)} />
{/if}

{#if reviewing}
  {@const r = reviewing}
  <RetouchDialog
    albumId={r.albumId}
    title={`${r.title} – ${r.artist}`}
    onclose={() => {
      reviewing = null;
      // A preview made in the dialog replaced the thumbnail; show the current state.
      if (items.some((p) => p.albumId === r.albumId)) reload();
    }}
    onchanged={() => dropped(r.albumId)}
  />
{/if}

<style>
  section {
    padding: 28px 32px;
    display: flex;
    flex-direction: column;
    gap: 20px;
  }
  h2 {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  h3 {
    font-size: 16px;
    font-weight: 600;
    margin: 4px 0 -8px;
  }
  p {
    margin: 0;
  }
  .small {
    font-size: 13px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .note {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .dot {
    display: inline-block;
    width: 10px;
    height: 10px;
    border-radius: 5px;
    margin-right: 8px;
    background: var(--fj-track);
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .dot.on {
    background: var(--fj-block);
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
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
  }
  .btn-quiet:hover:not(:disabled) {
    background: var(--fj-bg);
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .list li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px 16px;
    padding: 12px 0;
    border-top: 1px solid var(--fj-line);
  }
  .pair {
    flex-shrink: 0;
    display: flex;
    gap: 8px;
    padding: 4px;
    border: 0;
    border-radius: 18px;
    background: transparent;
  }
  .pair:hover,
  .pair:focus-visible {
    background: var(--fj-bg);
  }
  .thumb {
    position: relative;
    width: 96px;
    aspect-ratio: 1 / 1;
    border-radius: var(--fj-radius-cover);
    overflow: hidden;
    background: var(--fj-track);
  }
  .thumb img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .cap {
    position: absolute;
    left: 6px;
    bottom: 6px;
    padding: 1px 8px;
    border-radius: 10px;
    font-size: 11px;
    font-weight: 700;
    line-height: 16px;
    background: var(--fj-surface);
    color: var(--fj-text);
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .who {
    flex: 1 1 160px;
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .who strong,
  .who .muted {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .who a:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .acts {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    justify-content: flex-end;
    margin-left: auto;
  }
  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
    .acts {
      flex: 1 1 100%;
      justify-content: flex-start;
    }
    .thumb {
      width: 72px;
    }
  }
</style>
