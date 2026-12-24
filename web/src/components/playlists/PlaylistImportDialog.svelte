<script lang="ts">
  // Take over a playlist from another service: paste its link (the service is recognised and a preview
  // shown while you type) or upload a CSV export. Fjolka makes the playlist at once; songs the library
  // lacks are looked up in the background.
  import { onMount, untrack } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type ImportPreview, type ImportProvider } from "../../lib/api";
  import { guessProvider, importErrorText, looksLikeLink } from "../../lib/playlistImport";
  import Icon from "../ui/Icon.svelte";
  import Modal from "../ui/Modal.svelte";
  import LibraryPicker from "./LibraryPicker.svelte";
  import StatusChip from "../ui/StatusChip.svelte";
  import Switch from "../ui/Switch.svelte";

  let {
    onclose,
    ondone,
    ondoneMany,
    initialTab = "link",
    initialSource = "",
    initialUrl = "",
  }: {
    onclose: () => void;
    ondone: (playlistId: number, name: string) => void;
    /** Several lists were imported at once from the picker (or ones that only like songs). */
    ondoneMany?: (count: number) => void;
    /** "mine" opens the picker, with the service named by `initialSource` selected. */
    initialTab?: "link" | "mine";
    initialSource?: string;
    /** A link that is filled in already, so its preview shows right away. */
    initialUrl?: string;
  } = $props();

  // "Link or file", or the person's own favorites and playlists at a service (the picker).
  let tab = $state<"link" | "mine">("link");
  let picker = $state<ReturnType<typeof LibraryPicker>>();
  let pick = $state({ selected: 0, busy: false, progress: null as { done: number; total: number } | null });

  let providers = $state<ImportProvider[]>([]);
  let canFetch = $state(false);
  let online = $state(true);

  let url = $state(untrack(() => initialUrl));
  let file = $state<File | null>(null);
  let fileInput = $state<HTMLInputElement>();
  let preview = $state<ImportPreview | null>(null);
  let checking = $state(false);
  let linkError = $state("");

  let name = $state("");
  let nameTouched = false;
  let fetchMissing = $state(true);
  let sync = $state(false);
  let busy = $state(false);
  let error = $state("");

  onMount(() => {
    tab = initialTab;
    api
      .importProviders()
      .then((r) => {
        providers = r.items;
        canFetch = r.canFetch;
        online = r.online;
      })
      .catch(() => {});
  });

  const links = $derived(providers.filter((p) => !p.file));
  const guessed = $derived(guessProvider(url));
  const providerName = (id: string | null) => providers.find((p) => p.id === id)?.name ?? "";
  // The chip: what the server said, or the guess while the preview is still on its way.
  const chip = $derived(preview ? preview.providerName : providerName(guessed));
  const spotify = $derived(providers.some((p) => p.id === "spotify") && (!url.trim() || (preview?.provider ?? guessed) === "spotify"));
  const libraries = $derived(providers.filter((p) => p.library));

  // Preview while typing (debounced); a new text cancels the one before.
  $effect(() => {
    const text = url.trim();
    preview = null;
    linkError = "";
    checking = false;
    if (file || !looksLikeLink(text)) return;
    const ctrl = new AbortController();
    checking = true;
    const timer = setTimeout(() => {
      api
        .importPreview(text, ctrl.signal)
        .then((p) => {
          preview = p;
          checking = false;
          if (!nameTouched) name = p.name;
        })
        .catch((e) => {
          if (e.name === "AbortError") return;
          checking = false;
          linkError = importErrorText(e);
        });
    }, 450);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  });

  function pickCsv(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0];
    if (!f) return;
    file = f;
    url = "";
    error = "";
    sync = false;
    if (!nameTouched) name = f.name.replace(/\.[^.]+$/, "");
  }

  function dropFile() {
    file = null;
    if (fileInput) fileInput.value = "";
    if (!nameTouched) name = "";
  }

  const ready = $derived(!busy && !!name.trim() && (!!file || !!preview));
  const size = (n: number) => (n < 1024 * 1024 ? `${Math.max(1, Math.round(n / 1024))} KB` : `${(n / 1024 / 1024).toFixed(1)} MB`);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!ready) return;
    busy = true;
    error = "";
    try {
      const r = await api.importPlaylist({
        url: file ? undefined : preview?.url || url.trim(),
        file: file ?? undefined,
        name: name.trim(),
        sync: !file && sync,
        fetchMissing: canFetch && fetchMissing,
      });
      ondone(r.playlistId, name.trim());
    } catch (err) {
      error = importErrorText(err);
      busy = false;
    }
  }
</script>

<Modal title={m.pimport_title()} subtitle={m.pimport_subtitle()} width={520} {onclose}>
  {#if libraries.length}
    <div class="seg" role="group" aria-label={m.sp_tabs_label()}>
      <button type="button" aria-pressed={tab === "link"} onclick={() => (tab = "link")}>{m.sp_tab_link()}</button>
      <button type="button" aria-pressed={tab === "mine"} onclick={() => (tab = "mine")}>{m.lib_tab_mine()}</button>
    </div>
  {/if}

  {#if tab === "mine" && libraries.length}
    <LibraryPicker
      bind:this={picker}
      providers={libraries}
      {canFetch}
      initial={initialSource}
      {ondone}
      ondoneMany={(n) => (ondoneMany ? ondoneMany(n) : onclose())}
      onstate={(st) => (pick = st)}
    />
  {:else}
  <form id="pimport-form" onsubmit={submit}>
    {#if !file}
      <div class="field">
        <div class="label-row">
          <label for="pimport-url">{m.pimport_url_label()}</label>
          {#if chip}<StatusChip tone="info" label={chip} />{/if}
        </div>
        <!-- svelte-ignore a11y_autofocus (the dialog asks for exactly this one thing) -->
        <input
          id="pimport-url"
          bind:value={url}
          type="text"
          inputmode="url"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          autofocus={!initialUrl}
          placeholder={m.pimport_url_placeholder()}
          aria-invalid={linkError ? "true" : undefined}
          aria-describedby="pimport-url-note"
        />
        <p class="note muted" id="pimport-url-note" class:bad={!!linkError} role={linkError ? "alert" : undefined}>
          {#if linkError}
            {linkError}
          {:else if checking}
            {m.pimport_checking()}
          {:else if links.length}
            {m.pimport_supported({ names: links.map((p) => p.name).join(", ") })}{#if spotify}{" "}{m.pimport_spotify_hint()}{/if}
          {/if}
        </p>
      </div>
    {/if}

    {#if preview}
      <div class="preview">
        <span class="cover" aria-hidden="true">
          {#if preview.imageUrl}<img src={preview.imageUrl} alt="" referrerpolicy="no-referrer" />{:else}<Icon name="disc" size={26} />{/if}
        </span>
        <span class="pv-text">
          <span class="pv-name">{preview.name}</span>
          <span class="muted pv-meta num">{preview.providerName} · {m.track_count({ count: String(preview.trackCount) })}</span>
        </span>
      </div>
      {#if preview.truncated}
        <p class="trunc">
          <Icon name="clock" size={18} />
          <span>{m.pimport_truncated({ provider: preview.providerName, count: String(preview.trackCount) })}</span>
        </p>
      {/if}
    {/if}

    {#if file}
      <div class="preview">
        <span class="cover" aria-hidden="true"><Icon name="inbox" size={26} /></span>
        <span class="pv-text">
          <span class="pv-name">{file.name}</span>
          <span class="muted pv-meta num">CSV · {size(file.size)}</span>
        </span>
        <button type="button" class="x" aria-label={m.pimport_file_remove()} onclick={dropFile}><Icon name="close" size={18} /></button>
      </div>
    {:else if !preview}
      <div class="or" aria-hidden="true"><span>{m.pimport_or()}</span></div>
      <div class="upload">
        <button type="button" class="btn btn-secondary" onclick={() => fileInput?.click()}>
          <Icon name="upload" size={16} />
          {m.pimport_file_button()}
        </button>
        <span class="muted note">{m.pimport_file_hint()}</span>
      </div>
    {/if}
    <input bind:this={fileInput} class="visually-hidden" type="file" accept=".csv,text/csv,text/plain" tabindex="-1" aria-hidden="true" onchange={pickCsv} />

    {#if preview || file}
      <div class="field">
        <label for="pimport-name">{m.pimport_name()}</label>
        <input
          id="pimport-name"
          bind:value={name}
          required
          maxlength="200"
          autocomplete="off"
          oninput={() => (nameTouched = true)}
        />
      </div>

      <div class="options">
        {#if canFetch}
          <div class="opt">
            <span class="opt-text">
              <span class="opt-title" id="pimport-fetch">{m.pimport_fetch()}</span>
              <span class="muted note">{m.pimport_fetch_hint()}</span>
            </span>
            <Switch checked={fetchMissing} labelledby="pimport-fetch" onchange={(on) => (fetchMissing = on)} />
          </div>
        {:else}
          <p class="muted note plain">{m.pimport_fetch_off()}</p>
        {/if}
        {#if !file}
          <div class="opt">
            <span class="opt-text">
              <span class="opt-title" id="pimport-sync">{m.pimport_sync()}</span>
              <span class="muted note">{m.pimport_sync_hint()}</span>
            </span>
            <Switch checked={sync} labelledby="pimport-sync" onchange={(on) => (sync = on)} />
          </div>
        {/if}
      </div>
      {#if !online}<p class="muted note plain">{m.pimport_offline()}</p>{/if}
    {/if}

    {#if error}<p class="error" role="alert">{error}</p>{/if}
  </form>
  {/if}
  {#snippet footer()}
    <button type="button" class="btn btn-secondary" onclick={onclose}>{m.cancel()}</button>
    {#if tab === "mine" && libraries.length}
      <button type="button" class="btn btn-primary" disabled={pick.busy || !pick.selected} onclick={() => picker?.submit()}>
        {#if pick.progress}{m.sp_importing({ done: String(pick.progress.done), total: String(pick.progress.total) })}{:else if pick.selected === 0}{m.lib_import_none()}{:else if pick.selected === 1}{m.lib_import_one()}{:else}{m.lib_import_many({ count: String(pick.selected) })}{/if}
      </button>
    {:else}
      <button type="submit" form="pimport-form" class="btn btn-primary" disabled={!ready}>
        {busy ? m.pimport_submitting() : m.pimport_submit()}
      </button>
    {/if}
  {/snippet}
</Modal>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .label-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-height: 26px;
  }
  label {
    font-weight: 600;
    font-size: 14px;
  }
  .note {
    margin: 0;
    font-size: 13.5px;
    line-height: 1.4;
  }
  .note.bad {
    color: var(--fj-text);
    font-weight: 600;
  }
  .plain {
    margin: 0;
  }

  .preview {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 10px;
    border-radius: 18px;
    background: var(--fj-bg);
  }
  .cover {
    width: 72px;
    height: 72px;
    flex-shrink: 0;
    border-radius: 12px;
    background: var(--fj-alt-tint);
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
    overflow: hidden;
  }
  .cover img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .pv-text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .pv-name {
    font-weight: 700;
    font-size: 17px;
    overflow-wrap: anywhere;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .pv-meta {
    font-size: 14px;
  }
  .x {
    width: 44px;
    height: 44px;
    flex-shrink: 0;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .x:hover {
    background: var(--fj-surface);
    color: var(--fj-text);
  }
  .trunc {
    margin: 0;
    padding: 10px 14px;
    border-radius: 14px;
    background: var(--fj-alt-tint);
    font-size: 14px;
    line-height: 1.4;
    display: flex;
    gap: 10px;
    align-items: flex-start;
  }
  .trunc :global(svg) {
    flex-shrink: 0;
    margin-top: 1px;
  }

  .or {
    display: flex;
    align-items: center;
    gap: 12px;
    color: var(--fj-muted);
    font-size: 13px;
  }
  .or::before,
  .or::after {
    content: "";
    flex: 1;
    height: 1px;
    background: var(--fj-line);
  }
  .upload {
    display: flex;
    align-items: center;
    gap: 12px 16px;
    flex-wrap: wrap;
  }

  .options {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .opt {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 12px 14px;
    border-radius: 18px;
    background: var(--fj-bg);
  }
  .opt-text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .opt-title {
    font-weight: 600;
    font-size: 15px;
  }
  .seg {
    display: flex;
    gap: 4px;
    padding: 4px;
    border-radius: 24px;
    background: var(--fj-bg);
  }
  .seg button {
    flex: 1 1 auto;
    white-space: nowrap;
    min-height: 44px;
    border: 0;
    border-radius: 20px;
    background: transparent;
    color: var(--fj-muted);
    font-size: 14px;
    font-weight: 600;
    padding: 0 8px;
  }
  .seg button[aria-pressed="true"] {
    background: var(--fj-surface);
    color: var(--fj-text);
  }
  .error {
    margin: 0;
    padding: 10px 14px;
    border-radius: 14px;
    background: var(--fj-tint);
    font-size: 14px;
    font-weight: 600;
  }
</style>
