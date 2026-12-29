<script lang="ts">
  // Administration → Downloads → New releases and upgrades (admin).
  import Select from "../ui/Select.svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type ReleaseSettings } from "../../lib/api";
  import { toast } from "../../lib/toast.svelte";
  import SkippedEps from "./SkippedEps.svelte";

  let cfg = $state<ReleaseSettings | null>(null);
  let hours = $state("24");
  let autoEps = $state(false);
  let skipCoveredEps = $state(false);
  let upgradeLibrary = $state(false);
  let parallel = $state("3");
  let busy = $state(false);
  let msg = $state("");

  const options: [string, () => string][] = [
    ["6", () => m.rel_int_6()],
    ["12", () => m.rel_int_12()],
    ["24", () => m.rel_int_24()],
    ["72", () => m.rel_int_72()],
    ["168", () => m.rel_int_168()],
  ];

  const parallelOptions = Array.from({ length: 10 }, (_, i) => ({ value: String(i + 1), label: String(i + 1) }));

  function apply(c: ReleaseSettings) {
    cfg = c;
    hours = String(c.checkHours);
    autoEps = c.autoEps;
    skipCoveredEps = c.skipCoveredEps;
    upgradeLibrary = c.upgradeLibrary;
    parallel = String(c.parallelSearches);
  }
  const dirty = $derived(!!cfg && (Number(hours) !== cfg.checkHours || autoEps !== cfg.autoEps || skipCoveredEps !== cfg.skipCoveredEps || upgradeLibrary !== cfg.upgradeLibrary || Number(parallel) !== cfg.parallelSearches));

  $effect(() => {
    api.releaseSettings().then(apply).catch(() => (msg = m.error_generic()));
  });

  async function save(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    msg = "";
    try {
      apply(await api.setReleaseSettings({ checkHours: Number(hours), autoEps, skipCoveredEps, upgradeLibrary, parallelSearches: Number(parallel) }));
      toast.show(m.saved());
    } catch (err) {
      msg = err instanceof ApiError && err.status === 400 ? m.dl_err_invalid({ message: err.message }) : m.error_generic();
    } finally {
      busy = false;
    }
  }
</script>

<section class="card">
  <div class="head">
    <h2>{m.rel_settings_title()}</h2>
    <p class="muted">{m.rel_settings_hint()}</p>
  </div>
  <form onsubmit={save}>
    <label>
      <span>{m.rel_interval()}</span>
      <Select bind:value={hours} options={options.map(([value, label]) => ({ value, label: label() }))} label={m.rel_interval()} />
    </label>
    <label>
      <span>{m.rel_parallel()}</span>
      <Select bind:value={parallel} options={parallelOptions} label={m.rel_parallel()} />
      <small class="muted">{m.rel_parallel_hint()}</small>
    </label>
    <label class="check">
      <input type="checkbox" bind:checked={autoEps} />
      <span>
        {m.rel_auto_eps()}
        <small class="muted">{m.rel_auto_eps_hint()}</small>
      </span>
    </label>
    <label class="check">
      <input type="checkbox" bind:checked={skipCoveredEps} />
      <span>
        {m.rel_skip_covered_eps()}
        <small class="muted">{m.rel_skip_covered_eps_hint()}</small>
      </span>
    </label>
    <SkippedEps />
    <label class="check">
      <input type="checkbox" bind:checked={upgradeLibrary} />
      <span>
        {m.rel_upgrade_library()}
        <small class="muted">{m.rel_upgrade_library_hint()}</small>
      </span>
    </label>
    <div class="row">
      <button type="submit" class="btn btn-secondary" disabled={!dirty || busy}>{m.save()}</button>
      {#if msg}<span class="muted" role="status">{msg}</span>{/if}
    </div>
  </form>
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
    margin: 4px 0 0;
    max-width: 56ch;
  }
  form {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  label :global(.fj-select) {
    max-width: 320px;
  }
  small {
    font-weight: 400;
    font-size: 13px;
  }
  .check {
    flex-direction: row;
    align-items: flex-start;
    gap: 12px;
    min-height: 44px;
  }
  .check input {
    width: 20px;
    height: 20px;
    margin-top: 2px;
    accent-color: var(--fj-text);
    flex-shrink: 0;
  }
  .check span {
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-width: 62ch;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
  }
</style>
