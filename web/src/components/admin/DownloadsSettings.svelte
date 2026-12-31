<script lang="ts">
  // Administration → Downloads (admin): Prowlarr, download clients and quality profiles.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type ConnectionTest, type DownloadClient, type FormatInfo, type ProwlarrConfig, type QualityProfile } from "../../lib/api";
  import { sizeLimitText, testMessage } from "../../lib/downloads";
  import { prefs } from "../../lib/prefs.svelte";
  import { requests } from "../../lib/requests.svelte";
  import { toast } from "../../lib/toast.svelte";
  import ClientDialog from "./ClientDialog.svelte";
  import ImportSettings from "./ImportSettings.svelte";
  import ReleaseSettings from "./ReleaseSettings.svelte";
  import ProfileDialog from "./ProfileDialog.svelte";
  import StatusChip from "../ui/StatusChip.svelte";

  // Prowlarr
  let cfg = $state<ProwlarrConfig | null>(null);
  let url = $state("");
  let apiKey = $state("");
  // The address changed, so the saved key is not reused: the field is marked.
  let keyNeeded = $state(false);
  let enabled = $state(true);
  let busy = $state<"save" | "test" | null>(null);
  let test = $state<ConnectionTest | null>(null);
  let msg = $state("");

  function applyConfig(c: ProwlarrConfig) {
    cfg = c;
    url = c.url;
    enabled = c.enabled;
    apiKey = "";
  }
  const dirty = $derived(!!cfg && (url.trim() !== cfg.url || apiKey !== "" || enabled !== cfg.enabled));

  async function saveProwlarr(e: SubmitEvent) {
    e.preventDefault();
    busy = "save";
    msg = "";
    try {
      applyConfig(await api.setProwlarr({ url: url.trim(), apiKey: apiKey.trim() || undefined, enabled }));
      keyNeeded = false;
      msg = m.saved();
      // The rest of the app shows or hides what needs downloads.
      requests.loadInfo();
    } catch (err) {
      keyNeeded = err instanceof ApiError && err.code === "secret_required";
      msg = keyNeeded ? m.dl_secret_required() : err instanceof ApiError && err.status === 400 ? m.dl_err_invalid({ message: err.message }) : err instanceof ApiError && err.code === "no_secret_key" ? m.dl_err_no_key() : m.error_generic();
    } finally {
      busy = null;
    }
  }
  async function testProwlarr() {
    busy = "test";
    msg = "";
    try {
      test = await api.testProwlarr({ url: url.trim(), apiKey: apiKey.trim() });
      keyNeeded = test.code === "secret_required";
    } catch {
      test = null;
      msg = m.error_generic();
    } finally {
      busy = null;
    }
  }

  // Clients
  let clients = $state<DownloadClient[] | null>(null);
  let editing = $state<DownloadClient | "new" | null>(null);
  let confirmDelete = $state<number | null>(null);
  let clientTests = $state<Record<number, ConnectionTest | "busy">>({});

  const loadClients = () => api.downloadClients().then((c) => (clients = c)).catch(() => toast.show(m.error_generic()));
  async function testClient(c: DownloadClient) {
    clientTests[c.id] = "busy";
    try {
      clientTests[c.id] = await api.testDownloadClient({ id: c.id });
    } catch {
      delete clientTests[c.id];
      toast.show(m.error_generic());
    }
  }
  async function removeClient(c: DownloadClient) {
    try {
      await api.deleteDownloadClient(c.id);
      confirmDelete = null;
      requests.loadInfo();
      await loadClients();
    } catch {
      toast.show(m.error_generic());
    }
  }
  const savedClient = () => {
    editing = null;
    toast.show(m.saved());
    loadClients();
    requests.loadInfo();
  };

  // Profiles
  let profiles = $state<QualityProfile[] | null>(null);
  let formats = $state<FormatInfo[]>([]);
  let editingProfile = $state<QualityProfile | "new" | null>(null);
  let confirmProfile = $state<number | null>(null);

  const loadProfiles = () =>
    api
      .qualityProfiles()
      .then((r) => ((profiles = r.items), (formats = r.formats)))
      .catch(() => toast.show(m.error_generic()));
  const formatLabel = (code: string) => formats.find((f) => f.code === code)?.label ?? code;
  async function makeDefault(p: QualityProfile) {
    try {
      await api.setDefaultQualityProfile(p.id);
      await loadProfiles();
    } catch {
      toast.show(m.error_generic());
    }
  }
  async function removeProfile(p: QualityProfile) {
    try {
      await api.deleteQualityProfile(p.id);
      confirmProfile = null;
      await loadProfiles();
    } catch (err) {
      confirmProfile = null;
      toast.show(err instanceof ApiError && err.code === "default_profile" ? m.dl_err_default_profile() : m.error_generic());
    }
  }
  const savedProfile = () => {
    editingProfile = null;
    toast.show(m.saved());
    loadProfiles();
  };

  $effect(() => {
    api.prowlarr().then(applyConfig).catch(() => (msg = m.error_generic()));
    loadClients();
    loadProfiles();
  });

  const kindText = (c: DownloadClient) => (c.kind === "sabnzbd" ? m.dl_client_kind_sabnzbd_short() : m.dl_client_kind_qbittorrent_short());
</script>

<section class="card">
  <div class="head">
    <div>
      <h2>{m.dl_prowlarr_title()}</h2>
      <p class="muted">{m.dl_prowlarr_hint()}</p>
    </div>
    {#if cfg?.apiKeySet && cfg.url}<StatusChip tone={cfg.enabled ? "ok" : "muted"} label={cfg.enabled ? m.dl_enabled() : m.dl_client_disabled()} />{/if}
  </div>
  <form onsubmit={saveProwlarr}>
    <label>
      <span>{m.dl_url()}</span>
      <input bind:value={url} type="url" inputmode="url" placeholder="http://prowlarr:9696" autocomplete="off" spellcheck="false" />
    </label>
    <label>
      <span>{m.dl_api_key()}</span>
      <input bind:value={apiKey} oninput={() => (keyNeeded = false)} aria-invalid={keyNeeded} type="password" autocomplete="new-password" placeholder={cfg?.apiKeySet ? m.dl_secret_saved() : ""} />
    </label>
    <label class="check">
      <input type="checkbox" bind:checked={enabled} />
      <span>{m.dl_prowlarr_enabled()}</span>
    </label>
    {#if test}
      <p class="note" class:bad={!test.ok} role="status">{testMessage(test, "prowlarr")}</p>
    {/if}
    <div class="row">
      <button type="submit" class="btn btn-secondary" disabled={!dirty || busy !== null}>{m.save()}</button>
      <button type="button" class="btn btn-quiet" disabled={busy !== null} onclick={testProwlarr}>{busy === "test" ? m.dl_testing() : m.dl_test()}</button>
      {#if msg}<span class="muted" role="status">{msg}</span>{/if}
    </div>
  </form>
</section>

<section class="card">
  <div class="head">
    <div>
      <h2>{m.dl_clients_title()}</h2>
      <p class="muted">{m.dl_clients_hint()}</p>
    </div>
    <button type="button" class="btn btn-secondary add" onclick={() => (editing = "new")}>{m.dl_client_add()}</button>
  </div>
  {#if clients?.length}
    <ul class="list">
      {#each clients as c (c.id)}
        {@const t = clientTests[c.id]}
        <li>
          <div class="info">
            <div class="title">
              <strong>{c.name}</strong>
              <StatusChip tone="info" label={kindText(c)} />
              {#if !c.enabled}<StatusChip tone="muted" label={m.dl_client_disabled()} />{/if}
              {#if c.active}<StatusChip tone="wait" label={m.dl_client_active({ n: String(c.active) })} />{/if}
            </div>
            <span class="muted url">{c.url}</span>
            <span class="muted small">{[m.dl_client_category_line({ category: c.category }), m.dl_client_priority_line({ n: String(c.priority) })].join(" · ")}</span>
            {#if t && t !== "busy"}
              <span class="result" class:bad={!t.ok} role="status">{testMessage(t, "client")}</span>
            {/if}
          </div>
          <div class="actions">
            {#if confirmDelete === c.id}
              <button type="button" class="btn btn-secondary" onclick={() => removeClient(c)}>{m.dl_client_delete_confirm({ name: c.name })}</button>
              <button type="button" class="btn btn-quiet" onclick={() => (confirmDelete = null)}>{m.cancel()}</button>
            {:else}
              <button type="button" class="btn btn-quiet" disabled={t === "busy"} onclick={() => testClient(c)}>{t === "busy" ? m.dl_testing() : m.dl_test()}</button>
              <button type="button" class="btn btn-quiet" aria-label={m.dl_client_edit_aria({ name: c.name })} onclick={() => (editing = c)}>{m.dl_edit()}</button>
              <button type="button" class="btn btn-quiet" aria-label={m.dl_client_delete_aria({ name: c.name })} onclick={() => (confirmDelete = c.id)}>{m.dl_delete()}</button>
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {:else if clients}
    <p class="note">{m.dl_clients_empty()}</p>
  {/if}
</section>

<section class="card">
  <div class="head">
    <div>
      <h2>{m.dl_profiles_title()}</h2>
      <p class="muted">{m.dl_profiles_hint()}</p>
    </div>
    <button type="button" class="btn btn-secondary add" onclick={() => (editingProfile = "new")}>{m.dl_profile_add()}</button>
  </div>
  {#if profiles}
    <ul class="list">
      {#each profiles as p (p.id)}
        <li>
          <div class="info">
            <div class="title">
              <strong>{p.name}</strong>
              {#if p.default}<StatusChip tone="ok" label={m.dl_profile_default()} />{/if}
              {#if p.upgrade}<StatusChip tone="info" label={m.dl_profile_upgrade_line()} />{/if}
            </div>
            <ol class="order" aria-label={m.dl_profile_formats()}>
              {#each p.formats as code, i (code)}
                <li class:cut={code === p.cutoff}>{formatLabel(code)}</li>
              {/each}
            </ol>
            <span class="muted small">
              {[p.cutoff ? m.dl_profile_cutoff_line({ format: formatLabel(p.cutoff) }) : "", m.dl_profile_seeders_line({ n: String(p.minSeeders) }), p.preferExplicit ? m.dl_profile_explicit_line() : "", p.maxSizePercent === 0 ? m.dl_profile_max_size_none_line() : p.maxSizePercent !== 100 ? sizeLimitText(p, formats, prefs.locale) : "", p.inUse ? m.dl_profile_in_use({ n: String(p.inUse) }) : ""].filter(Boolean).join(" · ")}
            </span>
          </div>
          <div class="actions">
            {#if confirmProfile === p.id}
              <button type="button" class="btn btn-secondary" onclick={() => removeProfile(p)}>{m.dl_profile_delete_confirm({ name: p.name })}</button>
              <button type="button" class="btn btn-quiet" onclick={() => (confirmProfile = null)}>{m.cancel()}</button>
            {:else}
              {#if !p.default}<button type="button" class="btn btn-quiet" aria-label={m.dl_profile_make_default_aria({ name: p.name })} onclick={() => makeDefault(p)}>{m.dl_profile_make_default()}</button>{/if}
              <button type="button" class="btn btn-quiet" aria-label={m.dl_client_edit_aria({ name: p.name })} onclick={() => (editingProfile = p)}>{m.dl_edit()}</button>
              {#if !p.default}<button type="button" class="btn btn-quiet" aria-label={m.dl_client_delete_aria({ name: p.name })} onclick={() => (confirmProfile = p.id)}>{m.dl_delete()}</button>{/if}
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {/if}
</section>

<ImportSettings />

<ReleaseSettings />

{#if editing}
  <ClientDialog client={editing === "new" ? null : editing} onclose={() => (editing = null)} onsaved={savedClient} />
{/if}
{#if editingProfile}
  <ProfileDialog profile={editingProfile === "new" ? null : editingProfile} {formats} onclose={() => (editingProfile = null)} onsaved={savedProfile} />
{/if}

<style>
  input[aria-invalid="true"] {
    border-color: var(--fj-alt);
    outline: 2px solid var(--fj-alt);
  }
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
  .head {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 16px;
  }
  .head p {
    margin-top: 4px;
    max-width: 56ch;
  }
  .add {
    flex-shrink: 0;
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
  .check {
    flex-direction: row;
    align-items: center;
    gap: 12px;
    min-height: 44px;
  }
  .check input {
    width: 20px;
    height: 20px;
    accent-color: var(--fj-text);
    flex-shrink: 0;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
    padding: 0 14px;
  }
  .btn-quiet:hover:not(:disabled) {
    background: var(--fj-bg);
  }
  .note {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .note.bad {
    background: var(--fj-alt-tint);
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .list > li {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: 8px 16px;
    padding: 14px 0;
    border-top: 1px solid var(--fj-line);
  }
  .info {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .title {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px 8px;
  }
  .title strong {
    font-size: 16px;
  }
  .url {
    overflow-wrap: anywhere;
    font-size: 14px;
  }
  .small {
    font-size: 13px;
  }
  .result {
    font-size: 13px;
    font-weight: 600;
  }
  .result.bad {
    color: var(--fj-muted);
    text-decoration: underline wavy var(--fj-line);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    align-items: center;
    gap: 2px;
  }
  .order {
    list-style: none;
    margin: 2px 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    counter-reset: fmt;
  }
  .order li {
    counter-increment: fmt;
    height: 28px;
    padding: 0 10px 0 8px;
    border-radius: 14px;
    box-shadow: inset 0 0 0 1px var(--fj-line);
    font-size: 13px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }
  .order li::before {
    content: counter(fmt);
    width: 18px;
    height: 18px;
    border-radius: 9px;
    background: var(--fj-tint);
    font-size: 11px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .order li.cut {
    background: var(--fj-tint);
    box-shadow: inset 0 0 0 2px var(--fj-text);
  }

  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
    .head {
      flex-direction: column;
    }
    .list > li {
      grid-template-columns: minmax(0, 1fr);
    }
    .actions {
      justify-content: flex-start;
      margin-left: -14px;
    }
  }
</style>
