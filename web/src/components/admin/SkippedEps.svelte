<script lang="ts">
  // EPs that were not loaded automatically because their songs are all on albums.
  // Shown below the setting; each one can be loaded anyway. Closed at first.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type SkippedEp } from "../../lib/api";
  import { number } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";
  import { toast } from "../../lib/toast.svelte";
  import Icon from "../ui/Icon.svelte";

  let items = $state.raw<SkippedEp[]>([]);
  let failed = $state(false);
  let open = $state(false);
  let loading = $state<string | null>(null);

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium" }));

  async function reload() {
    failed = false;
    try {
      items = (await api.skippedEps()).items;
    } catch {
      failed = true;
    }
  }
  $effect(() => {
    reload();
  });

  async function load(ep: SkippedEp) {
    loading = ep.mbid;
    try {
      await api.loadSkippedEp(ep.mbid);
      items = items.filter((i) => i.mbid !== ep.mbid);
      toast.show(m.rel_skipped_loading({ title: ep.title }));
    } catch (e) {
      toast.show(m.error_generic());
      // Not on the list any more: it is out of date.
      if (e instanceof ApiError && e.status === 404) await reload();
    } finally {
      loading = null;
    }
  }
</script>

{#if failed}
  <div class="row">
    <span class="muted" role="alert">{m.cc_load_failed()}</span>
    <button type="button" class="btn btn-secondary" onclick={reload}>{m.retry()}</button>
  </div>
{:else if items.length > 0}
  <div class="skipped">
    <button type="button" class="head" aria-expanded={open} aria-controls="rel-skipped-list" onclick={() => (open = !open)}>
      <span class="chev" class:open aria-hidden="true"><Icon name="chevron" size={20} /></span>
      <span class="num">{m.rel_skipped_title({ n: number(items.length, prefs.locale) })}</span>
    </button>
    {#if open}
      <ul id="rel-skipped-list">
        {#each items as ep (ep.mbid)}
          <li>
            <div class="body">
              <span class="title">{ep.title}</span>
              <span class="muted small">{ep.artist}</span>
              {#if ep.albums.length > 0}
                <span class="small">
                  {m.rel_skipped_all_on()}
                  {#each ep.albums as a, i (i)}{#if i > 0}{", "}{/if}{#if a.id > 0}<a href={`/albums/${a.id}`}>{a.title}</a>{:else}{a.title}{/if}{/each}
                </span>
              {/if}
              <span class="muted small num">{dateFmt.format(new Date(ep.skippedAt))}</span>
            </div>
            <button type="button" class="btn btn-secondary" disabled={loading !== null} aria-label={m.rel_skipped_load_aria({ title: ep.title })} onclick={() => load(ep)}>
              {m.rel_skipped_load()}
            </button>
          </li>
        {/each}
      </ul>
    {/if}
  </div>
{/if}

<style>
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    font-size: 14px;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 44px;
    padding: 0 16px 0 8px;
    border: 0;
    border-radius: 22px;
    background: var(--fj-bg);
    font-size: 14px;
    font-weight: 600;
  }
  .chev {
    display: flex;
    transform: rotate(-90deg);
    transition: transform 0.15s;
  }
  .chev.open {
    transform: none;
  }
  ul {
    list-style: none;
    margin: 4px 0 0;
    padding: 0;
  }
  li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px 16px;
    padding: 12px 4px;
    border-top: 1px solid var(--fj-line);
  }
  li:first-child {
    border-top: 0;
  }
  .body {
    flex: 1 1 200px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
    overflow-wrap: anywhere;
  }
  .title {
    font-weight: 600;
  }
  .small {
    font-size: 13px;
  }
  a {
    text-decoration: underline;
  }
</style>
