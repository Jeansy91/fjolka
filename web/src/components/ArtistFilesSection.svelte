<script lang="ts">
  // Admin: artist.nfo and artist images in the artist folders of the music
  // library. Reading always happens; creating missing files is opt-in.
  import Select from "./Select.svelte";
  import Switch from "./Switch.svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, ApiError, type ArtistFilesStatus } from "../lib/api";
  import { number } from "../lib/format";
  import { prefs } from "../lib/prefs.svelte";
  import { toast } from "../lib/toast.svelte";

  type Language = "de" | "en";

  let status = $state<ArtistFilesStatus | null>(null);
  let loadFailed = $state(false);
  // What is being saved; shown until the server has answered.
  let pending = $state<{ write: boolean; language: Language } | null>(null);
  let starting = $state(false);

  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;
  // Bumped to drop answers of older status requests.
  let generation = 0;

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));
  const n = (v: number) => number(v, prefs.locale);

  // Poll the status: every 2 s while a run is on, slowly otherwise.
  async function poll() {
    clearTimeout(timer);
    if (stopped) return;
    const gen = ++generation;
    try {
      const s = await api.artistFiles();
      if (gen !== generation || stopped) return;
      status = s;
      loadFailed = false;
    } catch {
      if (gen !== generation || stopped) return;
      loadFailed = !status;
    }
    timer = setTimeout(poll, status?.running ? 2000 : 10000);
  }

  $effect(() => {
    stopped = false;
    poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  const write = $derived(pending?.write ?? status?.write ?? false);
  const language = $derived<Language>(pending?.language ?? (status?.language || prefs.locale)); // "" until somebody chose one

  async function save(next: { write: boolean; language: Language }) {
    if (pending) return;
    pending = next;
    generation++;
    clearTimeout(timer);
    try {
      status = await api.setArtistFiles(next);
      toast.show(m.saved());
    } catch {
      toast.show(m.af_failed());
    } finally {
      pending = null;
      poll();
    }
  }

  async function run() {
    if (starting) return;
    starting = true;
    try {
      await api.runArtistFiles();
    } catch (e) {
      // 409: already running, the status shows it.
      if (!(e instanceof ApiError && e.status === 409)) toast.show(m.af_failed());
    }
    await poll();
    starting = false;
  }

  const withoutFolder = $derived(status ? Math.max(0, status.counts.artists - status.counts.folders) : 0);
  // Before the first run there is nothing to count yet.
  const counted = $derived(!!status && (status.counts.folders > 0 || !!status.finishedAt));
</script>

<section class="card">
  <h2>{m.af_title()}</h2>
  <p class="muted">{m.af_intro()}</p>

  {#if status}
    <div class="setting">
      <div class="text">
        <strong id="artist-files-write">{m.af_write()}</strong>
        <span class="muted small">{m.af_write_hint()}</span>
      </div>
      <Switch checked={write} labelledby="artist-files-write" disabled={!!pending} onchange={(on) => save({ write: on, language })} />
    </div>

    {#if write}
      <div class="language">
        <span aria-hidden="true">{m.af_language()}</span>
        <Select
          value={language}
          onchange={(v) => save({ write: true, language: v as Language })}
          disabled={!!pending}
          label={m.af_language()}
          options={[
            { value: "de", label: "Deutsch" },
            { value: "en", label: "English" },
          ]}
        />
      </div>
      {#if !status.writable}<p class="note" role="status">{m.af_readonly()}</p>{/if}
      {@const failed = status.last.writeFailed}
      {#if failed > 0}
        <p class="note num" role="status">{failed === 1 ? m.af_write_failed_one() : m.af_write_failed_other({ count: n(failed) })}</p>
      {/if}
    {/if}

    {#if counted}
      {@const c = status.counts}
      <p class="num">
        {c.folders === 1
          ? m.af_stats_one({ nfo: n(c.nfo), images: n(c.images) })
          : m.af_stats_other({ nfo: n(c.nfo), folders: n(c.folders), images: n(c.images) })}
      </p>
      {#if withoutFolder > 0}
        <p class="muted num small">{withoutFolder === 1 ? m.af_no_folder_one() : m.af_no_folder_other({ count: n(withoutFolder) })}</p>
      {/if}
      {#if c.broken > 0}
        <p class="note num">{c.broken === 1 ? m.af_broken_one() : m.af_broken_other({ count: n(c.broken) })}</p>
      {/if}
    {/if}

    {#if status.running}
      <p class="muted num" role="status">
        {status.total > 0 ? m.af_running({ done: n(status.processed), total: n(status.total) }) : m.af_starting()}
      </p>
    {:else if status.finishedAt}
      <p class="muted">{m.af_last({ date: dateFmt.format(new Date(status.finishedAt)) })}</p>
    {:else}
      <p class="muted">{m.af_never()}</p>
    {/if}
    {#if status.error}<p class="note">{status.error}</p>{/if}

    <div class="row">
      <button type="button" class="btn btn-primary" disabled={status.running || starting || !!pending} onclick={run}>{m.af_run()}</button>
    </div>
  {:else if loadFailed}
    <p class="note" role="alert">{m.af_load_failed()}</p>
  {/if}
</section>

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
  p {
    margin: 0;
  }
  .small {
    font-size: 13px;
  }
  .note {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .setting {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .language {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  .language :global(.fj-select) {
    width: 200px;
    max-width: 100%;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
  }
  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
  }
</style>
