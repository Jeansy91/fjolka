<script lang="ts">
  // Admin dialog for a manual search: every release Prowlarr found for the
  // album with its score and, when it doesn't qualify, the reasons why.
  import Select from "../ui/Select.svelte";
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type QualityProfile, type ReleaseCandidate, type ReleaseSearch } from "../../lib/api";
  import { rejectionText } from "../../lib/downloads";
  import { ago, fileSize } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";
  import { toast } from "../../lib/toast.svelte";
  import Modal from "../ui/Modal.svelte";

  let {
    mbid,
    title,
    artist,
    profileId,
    onclose,
    ongrabbed,
  }: {
    mbid: string;
    title: string;
    artist: string;
    profileId: number | null;
    onclose: () => void;
    ongrabbed: () => void;
  } = $props();

  let result = $state<ReleaseSearch | null>(null);
  let error = $state("");
  let profiles = $state<QualityProfile[]>([]);
  // svelte-ignore state_referenced_locally (the choice starts from the album's profile)
  let chosen = $state<number | null>(profileId);
  let onlyGood = $state(false);
  let grabbing = $state<string | null>(null);
  let ctrl: AbortController | null = null;

  function errorText(e: unknown): string {
    if (!(e instanceof ApiError)) return m.error_generic();
    switch (e.code) {
      case "not_configured":
        return m.dl_err_not_configured();
      case "expired":
        return m.dl_err_expired();
      case "download_active":
        return m.dl_err_download_active();
      case "no_client":
        return m.dl_err_no_client();
      case "upstream":
        return m.dl_err_upstream({ message: e.message });
      default:
        return m.error_generic();
    }
  }

  async function search() {
    ctrl?.abort();
    ctrl = new AbortController();
    result = null;
    error = "";
    try {
      result = await api.searchReleases(mbid, ctrl.signal);
    } catch (e) {
      if ((e as Error).name === "AbortError") return;
      error = errorText(e);
    }
  }

  onMount(() => {
    api.qualityProfiles().then((r) => (profiles = r.items)).catch(() => {});
    search();
    return () => ctrl?.abort();
  });

  async function pickProfile(v: string) {
    chosen = v === "" ? null : Number(v);
    try {
      await api.setWantedProfile(mbid, chosen);
    } catch (err) {
      toast.show(errorText(err));
      return;
    }
    search();
  }

  async function grab(c: ReleaseCandidate) {
    grabbing = `${c.indexerId}/${c.guid}`;
    try {
      const d = await api.grabRelease(mbid, c);
      toast.show(m.dl_grabbed({ client: d.client ?? "" }));
      ongrabbed();
    } catch (e) {
      toast.show(errorText(e));
      grabbing = null;
    }
  }

  const shown = $derived((result?.results ?? []).filter((c) => !onlyGood || c.accepted));
  const good = $derived((result?.results ?? []).filter((c) => c.accepted).length);
  const defaultName = $derived(profiles.find((p) => p.default)?.name ?? "");
</script>

<Modal title={m.dl_search_title()} subtitle={`${artist} – ${title}`} {onclose} width={880}>
  <div class="tools">
    <label class="profile">
      <span class="muted">{m.dl_search_profile()}</span>
      <Select
        value={chosen === null ? "" : String(chosen)}
        onchange={pickProfile}
        disabled={!profiles.length}
        label={m.dl_search_profile()}
        options={[
          { value: "", label: m.dl_search_profile_default({ name: defaultName }) },
          ...profiles.filter((p) => !p.default).map((p) => ({ value: String(p.id), label: p.name })),
        ]}
      />
    </label>
    {#if result}
      <label class="check">
        <input type="checkbox" bind:checked={onlyGood} />
        <span>{m.dl_search_only_good()}</span>
      </label>
      <button type="button" class="btn btn-quiet" onclick={search}>{m.dl_search_again()}</button>
    {/if}
  </div>

  {#if error}
    <p class="msg bad" role="alert">{error}</p>
    <div><button type="button" class="btn btn-secondary" onclick={search}>{m.retry()}</button></div>
  {:else if !result}
    <div class="loading" role="status" aria-live="polite">
      <span class="spinner" aria-hidden="true"></span>
      <p class="muted">{m.dl_search_loading()}</p>
    </div>
  {:else}
    <p class="muted small" role="status">
      {m.dl_search_summary({ total: String(result.results.length), good: String(good) })}
      {#if result.queries.length} · {m.dl_search_queries({ queries: result.queries.map((q) => `“${q}”`).join(", ") })}{/if}
    </p>
    {#if !shown.length}
      <p class="msg">{result.results.length ? m.dl_search_none_good() : m.dl_search_none()}</p>
    {:else}
      <div class="head" aria-hidden="true"><span>{m.dl_score_col()}</span></div>
      <ul class="results">
        {#each shown as c (c.indexerId + "/" + c.guid)}
          <li class:rejected={!c.accepted}>
            <div class="release">
              <span class="rtitle">{c.title}</span>
              <span class="facts">
                {#if c.formatLabel}<span class="fmt">{c.formatLabel}</span>{:else}<span class="fmt none">?</span>{/if}
                {#if c.edition}<span class="fmt ed {c.edition}">{c.edition === "clean" ? m.dl_edition_clean() : m.dl_edition_explicit()}</span>{/if}
                <span>{c.indexer}</span>
                <span class="num">{fileSize(c.size, prefs.locale)}</span>
                {#if c.protocol === "torrent"}
                  <span class="num">{c.seeders === null ? m.dl_seeders_unknown() : m.dl_seeders({ n: String(c.seeders) })}</span>
                {:else}
                  <span>{m.dl_usenet()}</span>
                {/if}
                {#if c.publishedAt}<span>{ago(c.publishedAt, prefs.locale)}</span>{/if}
              </span>
              {#if c.rejections.length}
                <ul class="why" aria-label={m.dl_rejections()}>
                  {#each c.rejections as r, i (i)}
                    <li>{rejectionText(r, prefs.locale)}</li>
                  {/each}
                </ul>
              {/if}
            </div>
            <div class="pts" class:neg={c.score < 0}>
              <span class="num">{c.score}</span>
              <small>{m.dl_score_col()}</small>
            </div>
            <button
              type="button"
              class="btn {c.accepted ? 'btn-primary' : 'btn-secondary'}"
              disabled={grabbing !== null}
              aria-label={m.dl_grab_aria({ title: c.title })}
              onclick={() => grab(c)}>{c.accepted ? m.dl_grab() : m.dl_grab_anyway()}</button
            >
          </li>
        {/each}
      </ul>
    {/if}
  {/if}
</Modal>

<style>
  .tools {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 16px;
  }
  .profile {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 14px;
    font-weight: 600;
    flex: 1 1 280px;
    min-width: 0;
  }
  .profile span {
    flex-shrink: 0;
  }
  .profile :global(.fj-select) {
    min-width: 0;
    max-width: 320px;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 44px;
    font-size: 14px;
    font-weight: 600;
  }
  .check input {
    width: 20px;
    height: 20px;
    accent-color: var(--fj-text);
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
    padding: 0 14px;
  }
  .btn-quiet:hover {
    background: var(--fj-bg);
  }
  p {
    margin: 0;
  }
  .small {
    font-size: 13px;
  }
  .msg {
    background: var(--fj-tint);
    padding: 12px 16px;
    border-radius: 14px;
    font-size: 14px;
  }
  .msg.bad {
    background: var(--fj-alt-tint);
  }
  .loading {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 24px 0;
  }
  .spinner {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    border: 3px solid var(--fj-track);
    border-top-color: var(--fj-text);
    animation: spin 0.9s linear infinite;
    flex-shrink: 0;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .results {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
  }
  .results > li {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 64px 132px;
    align-items: center;
    gap: 10px 16px;
    padding: 14px 0;
    border-top: 1px solid var(--fj-line);
  }
  .results > li.rejected .release {
    opacity: 0.78;
  }
  .release {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }
  .rtitle {
    font-weight: 600;
    font-size: 15px;
    overflow-wrap: anywhere;
  }
  .facts {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 2px 12px;
    font-size: 13px;
    color: var(--fj-muted);
  }
  .fmt {
    background: var(--fj-tint);
    color: var(--fj-text);
    font-weight: 700;
    font-size: 12px;
    padding: 2px 9px;
    border-radius: 10px;
  }
  .fmt.none {
    background: transparent;
    box-shadow: inset 0 0 0 1px var(--fj-line);
    color: var(--fj-muted);
  }
  .fmt.ed {
    background: transparent;
    box-shadow: inset 0 0 0 1px var(--fj-line);
    color: var(--fj-text);
  }
  .fmt.ed.clean {
    color: var(--fj-muted);
  }
  .head {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 64px 132px;
    gap: 16px;
    margin-top: 10px;
    padding-bottom: 6px;
    font-size: 12px;
    font-weight: 600;
    color: var(--fj-muted);
  }
  .head span {
    grid-column: 2;
    text-align: right;
  }
  .pts {
    text-align: right;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
  .pts small {
    display: none;
    font-size: 12px;
    font-weight: 500;
    color: var(--fj-muted);
  }
  .pts.neg {
    color: var(--fj-muted);
    font-weight: 500;
  }
  .results .btn {
    width: 100%;
  }
  .why {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .why li {
    background: var(--fj-alt-tint);
    border-radius: 10px;
    padding: 2px 10px;
    font-size: 12.5px;
    font-weight: 600;
    line-height: 1.5;
  }
  @media (max-width: 640px) {
    .head {
      display: none;
    }
    .results > li {
      grid-template-columns: 76px minmax(0, 1fr);
    }
    .results > li .release {
      grid-column: 1 / -1;
    }
    .pts {
      text-align: left;
      display: flex;
      flex-direction: column;
    }
    .pts small {
      display: block;
    }
    .profile {
      flex-direction: column;
      align-items: stretch;
      gap: 4px;
    }
    .profile :global(.fj-select) {
      max-width: none;
    }
  }
</style>
