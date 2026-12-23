<script lang="ts">
  // Add or edit a download client: qBittorrent for torrents, SABnzbd for Usenet.
  // The saved password or API key is never shown; leaving the field empty keeps it.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type ClientKind, type ConnectionTest, type DownloadClient } from "../../lib/api";
  import { testMessage } from "../../lib/downloads";
  import { onMount } from "svelte";
  import Modal from "../ui/Modal.svelte";

  let {
    client = null,
    onclose,
    onsaved,
  }: {
    client?: DownloadClient | null;
    onclose: () => void;
    onsaved: () => void;
  } = $props();

  // The form starts from the client it was opened for.
  // svelte-ignore state_referenced_locally
  const start = client;
  let kind = $state<ClientKind>(start?.kind ?? "qbittorrent");
  let name = $state(start?.name ?? "");
  let url = $state(start?.url ?? "");
  let username = $state(start?.username ?? "");
  let secret = $state("");
  // The address changed, so the saved secret is not reused: the field is marked.
  let secretNeeded = $state(false);
  let category = $state(start?.category ?? "fjolka");
  let savePath = $state(start?.savePath ?? "");
  let remotePath = $state(start?.remotePath ?? "");
  let localPath = $state(start?.localPath ?? "");
  let priority = $state(String(start?.priority ?? 1));
  let enabled = $state(start?.enabled ?? true);
  let busy = $state<"save" | "test" | null>(null);
  let error = $state("");
  let test = $state<ConnectionTest | null>(null);

  // The folders Fjolka may read downloads from.
  let allowed = $state<string[]>([]);
  onMount(async () => {
    try {
      allowed = (await api.importSettings()).downloads.paths;
    } catch {
      allowed = [];
    }
  });

  const isSab = $derived(kind === "sabnzbd");
  const secretSaved = $derived(client?.secretSet ?? false);
  // The completed folder matters with SABnzbd's NZB key, which can't ask about finished downloads.
  const nzbKey = $derived(isSab && (test?.notes ?? []).includes("nzb_key_only"));
  const showComplete = $derived(isSab && (nzbKey || savePath.trim() !== ""));

  // Suggest the usual port and name when the kind changes in a fresh form.
  function pickKind(k: ClientKind) {
    kind = k;
    test = null;
    if (!client) savePath = "";
    if (client) return;
    if (!name || name === "qBittorrent" || name === "SABnzbd") name = k === "sabnzbd" ? "SABnzbd" : "qBittorrent";
    if (!url || url === "http://qbittorrent:8080" || url === "http://sabnzbd:8080") url = k === "sabnzbd" ? "http://sabnzbd:8080" : "http://qbittorrent:8080";
  }

  const form = () => ({
    kind,
    name: name.trim(),
    url: url.trim(),
    username: isSab ? "" : username.trim(),
    secret,
    category: category.trim(),
    savePath: savePath.trim(),
    remotePath: remotePath.trim(),
    localPath: localPath.trim(),
    enabled,
    priority: Number.parseInt(priority, 10) || 1,
  });

  async function runTest() {
    busy = "test";
    error = "";
    try {
      const f = form();
      test = await api.testDownloadClient({ id: client?.id, kind: f.kind, url: f.url, username: f.username, secret: f.secret, category: f.category, savePath: f.savePath, remotePath: f.remotePath, localPath: f.localPath });
      secretNeeded = test.code === "secret_required";
    } catch {
      test = null;
      error = m.error_generic();
    } finally {
      busy = null;
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    error = "";
    if ((remotePath.trim() === "") !== (localPath.trim() === "")) {
      error = m.imp_err_map_both();
      return;
    }
    busy = "save";
    try {
      if (client) await api.updateDownloadClient(client.id, form());
      else await api.createDownloadClient(form());
      onsaved();
    } catch (err) {
      secretNeeded = err instanceof ApiError && err.code === "secret_required";
      error = secretNeeded ? m.dl_secret_required() : err instanceof ApiError && err.code === "name_taken" ? m.dl_err_name_taken() : err instanceof ApiError && err.code === "outside_downloads" ? m.dl_err_outside_downloads({ dirs: (((err.data?.dirs as string[] | undefined) ?? allowed).join(", ")) }) : err instanceof ApiError && err.status === 400 ? m.dl_err_invalid({ message: err.message }) : err instanceof ApiError && err.code === "no_secret_key" ? m.dl_err_no_key() : m.error_generic();
      busy = null;
    }
  }
</script>

<Modal title={client ? m.dl_client_dialog_edit({ name: client.name }) : m.dl_client_dialog_add()} {onclose} width={560}>
  <form id="client-form" onsubmit={save}>
    <fieldset class="kinds">
      <legend>{m.dl_client_kind()}</legend>
      <div class="choices">
        {#each [["qbittorrent", m.dl_client_kind_qbittorrent()], ["sabnzbd", m.dl_client_kind_sabnzbd()]] as [value, label] (value)}
          <button type="button" class="choice" aria-pressed={kind === value} disabled={!!client} onclick={() => pickKind(value as ClientKind)}>{label}</button>
        {/each}
      </div>
    </fieldset>
    <label>
      <span>{m.dl_client_name()}</span>
      <input bind:value={name} required maxlength="60" autocomplete="off" />
    </label>
    <label>
      <span>{m.dl_url()}</span>
      <input bind:value={url} type="url" required inputmode="url" placeholder={isSab ? "http://sabnzbd:8080" : "http://qbittorrent:8080"} autocomplete="off" spellcheck="false" />
    </label>
    {#if !isSab}
      <label>
        <span>{m.dl_client_username()}</span>
        <input bind:value={username} autocomplete="off" maxlength="100" />
      </label>
    {/if}
    <label>
      <span>{isSab ? m.dl_client_apikey() : m.dl_client_password()}</span>
      <input bind:value={secret} oninput={() => (secretNeeded = false)} aria-invalid={secretNeeded} type="password" autocomplete="new-password" placeholder={secretSaved ? m.dl_secret_saved() : ""} />
      {#if isSab}<small class="muted">{m.dl_client_apikey_hint()}</small>{/if}
    </label>
    <label>
      <span>{m.dl_client_category()}</span>
      <input bind:value={category} maxlength="60" autocomplete="off" />
      <small class="muted">{m.dl_client_category_hint()}</small>
    </label>
    {#if !isSab}
      <label>
        <span>{m.dl_client_savepath()}</span>
        <input bind:value={savePath} maxlength="300" autocomplete="off" spellcheck="false" placeholder="/downloads/music" />
        <small class="muted">{m.dl_client_savepath_hint()}</small>
      </label>
    {/if}
    {#if showComplete}
      <label>
        <span>{m.dl_client_complete()}</span>
        <input bind:value={savePath} maxlength="300" autocomplete="off" spellcheck="false" placeholder={allowed[0] ? `${allowed[0]}/complete/${category.trim() || "fjolka"}` : "/downloads/complete/fjolka"} />
        <small class="muted">{m.dl_client_complete_hint()}</small>
      </label>
    {/if}
    <fieldset class="mapping">
      <legend>{m.imp_map_title()}</legend>
      <p class="muted hint">{m.imp_map_hint()}</p>
      <div class="two">
        <label>
          <span>{m.imp_map_remote()}</span>
          <input bind:value={remotePath} maxlength="300" autocomplete="off" spellcheck="false" placeholder="/downloads" />
        </label>
        <label>
          <span>{m.imp_map_local()}</span>
          <input bind:value={localPath} maxlength="300" autocomplete="off" spellcheck="false" placeholder={allowed[0] ?? "/downloads"} />
          {#if allowed.length > 0}<small class="muted">{m.imp_map_local_hint({ dirs: allowed.join(", ") })}</small>{/if}
        </label>
      </div>
    </fieldset>
    <div class="two">
      <label>
        <span>{m.dl_client_priority()}</span>
        <input bind:value={priority} type="number" inputmode="numeric" min="1" max="99" step="1" />
        <small class="muted">{m.dl_client_priority_hint()}</small>
      </label>
      <label class="check">
        <input type="checkbox" bind:checked={enabled} />
        <span>{m.dl_client_enabled()}</span>
      </label>
    </div>
    {#if test}
      <p class="note" class:bad={!test.ok} role="status">{testMessage(test, "client")}</p>
    {/if}
    {#if error}<p class="note bad" role="alert">{error}</p>{/if}
  </form>
  {#snippet footer()}
    <button type="button" class="btn btn-secondary" disabled={busy !== null} onclick={runTest}>{busy === "test" ? m.dl_testing() : m.dl_test()}</button>
    <button type="submit" form="client-form" class="btn btn-primary" disabled={busy !== null}>{m.save()}</button>
  {/snippet}
</Modal>

<style>
  input[aria-invalid="true"] {
    border-color: var(--fj-alt);
    outline: 2px solid var(--fj-alt);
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
  small {
    font-weight: 400;
    font-size: 13px;
  }
  fieldset {
    border: 0;
    margin: 0;
    padding: 0;
  }
  legend {
    font-weight: 600;
    font-size: 14px;
    padding: 0;
    margin-bottom: 8px;
  }
  .mapping {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding-top: 4px;
  }
  .hint {
    margin: 0;
    font-size: 13px;
    max-width: 62ch;
  }
  .choices {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .choice {
    min-height: 44px;
    padding: 0 18px;
    border-radius: 22px;
    border: 0;
    background: var(--fj-bg);
    box-shadow: 0 0 0 1px var(--fj-line);
    font-size: 15px;
  }
  .choice[aria-pressed="true"] {
    box-shadow: 0 0 0 2px var(--fj-text);
    font-weight: 600;
  }
  .choice:disabled {
    cursor: default;
    opacity: 0.6;
  }
  .two {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 16px;
    align-items: start;
  }
  .check {
    flex-direction: row;
    align-items: center;
    gap: 12px;
    min-height: 44px;
    margin-top: 22px;
  }
  .check input {
    width: 20px;
    height: 20px;
    accent-color: var(--fj-text);
    flex-shrink: 0;
  }
  .note {
    margin: 0;
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .note.bad {
    background: var(--fj-alt-tint);
  }
  @media (max-width: 520px) {
    .two {
      grid-template-columns: 1fr;
    }
    .check {
      margin-top: 0;
    }
  }
</style>
