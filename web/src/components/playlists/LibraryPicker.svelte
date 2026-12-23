<script lang="ts">
  // "Meine Playlists": the person's own favorites and playlists at a service, to tick and take over. How
  // Fjolka gets to see them depends on the service: Spotify through the connected account, Deezer through the
  // link of the public profile, YouTube Music through an uploaded Google Takeout. Every service that can
  // list a library (see LibraryLister in the backend) shows up here without more code.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type ImportProvider, type Library, type LibrarySource } from "../../lib/api";
  import { importErrorText } from "../../lib/playlistImport";
  import { prefs } from "../../lib/prefs.svelte";
  import GuideWizard, { type Step } from "../ui/GuideWizard.svelte";
  import Icon from "../ui/Icon.svelte";
  import SpotifyWizard from "./SpotifyWizard.svelte";
  import StatusChip from "../ui/StatusChip.svelte";
  import Switch from "../ui/Switch.svelte";

  let {
    providers,
    canFetch,
    initial = "",
    ondone,
    ondoneMany,
    onstate,
  }: {
    /** The providers that list a library. */
    providers: ImportProvider[];
    canFetch: boolean;
    initial?: string;
    ondone: (playlistId: number, name: string) => void;
    ondoneMany: (count: number) => void;
    /** What the dialog's button shows. */
    onstate: (s: { selected: number; busy: boolean; progress: { done: number; total: number } | null }) => void;
  } = $props();

  // svelte-ignore state_referenced_locally (the dialog mounts the picker once the services are known)
  let source = $state(initial && providers.some((p) => p.id === initial) ? initial : (providers[0]?.id ?? ""));
  let libs = $state<Record<string, Library | null>>({});
  let failed = $state<Record<string, string>>({});
  let selected = $state<string[]>([]);
  // Takeout lists the person may correct: is this list their favorites?
  let favOverride = $state<Record<string, boolean>>({});
  let progress = $state<{ done: number; total: number } | null>(null);
  let busy = $state(false);
  let error = $state("");

  let likeSongs = $state(true);
  let alsoPlaylist = $state(false);
  let fetchMissing = $state(true);
  let sync = $state(true);

  let guide = $state<"deezer" | "ytmusic" | "spotify" | null>(null);
  let profileLink = $state("");
  let profileBusy = $state(false);
  let profileError = $state("");
  let editingProfile = $state(false);
  let uploading = $state(false);
  let uploadError = $state("");
  let fileInput = $state<HTMLInputElement>();

  const prov = $derived(providers.find((p) => p.id === source));
  const lib = $derived(libs[source] ?? null);
  const mode = $derived(prov?.library ?? "");
  const day = (iso: string) => new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium" }).format(new Date(iso));

  function load(id: string, force = false) {
    if (!force && libs[id] !== undefined) return;
    libs[id] = null;
    failed[id] = "";
    api
      .importLibrary(id)
      .then((l) => (libs[id] = l))
      .catch((e) => (failed[id] = importErrorText(e)));
  }

  onMount(() => {
    if (source) load(source);
  });

  function choose(id: string) {
    source = id;
    selected = [];
    error = "";
    profileError = uploadError = "";
    editingProfile = false;
    load(id);
  }

  const isFav = (s: LibrarySource) => favOverride[s.ref] ?? s.kind === "favorites";
  const pickable = (s: LibrarySource) => s.importable && (!s.imported || s.updatable);
  const rowName = (s: LibrarySource) => (s.kind === "favorites" ? m.lib_fav_row() : s.kind === "library" && mode === "archive" ? m.lib_library_row() : s.name);
  const importName = (s: LibrarySource) => (s.kind === "favorites" ? m.lib_fav_name({ service: prov?.name ?? "" }) : s.name);
  const chosen = $derived((lib?.sources ?? []).filter((s) => selected.includes(s.ref) && pickable(s)));
  const anyFav = $derived(chosen.some(isFav));
  const hasForeign = $derived((lib?.sources ?? []).some((s) => !s.importable && !s.imported));

  $effect(() => {
    onstate({ selected: chosen.length, busy, progress });
  });

  function toggle(ref: string, on: boolean) {
    selected = on ? [...selected, ref] : selected.filter((x) => x !== ref);
  }

  async function connectProfile(link: string): Promise<string | null> {
    try {
      libs[source] = await api.setImportProfile(source, link);
      editingProfile = false;
      profileLink = "";
      selected = [];
      return null;
    } catch (e) {
      return importErrorText(e);
    }
  }

  async function submitProfile(e: SubmitEvent) {
    e.preventDefault();
    if (!profileLink.trim() || profileBusy) return;
    profileBusy = true;
    profileError = (await connectProfile(profileLink.trim())) ?? "";
    profileBusy = false;
  }

  async function upload(file: File): Promise<string | null> {
    uploading = true;
    uploadError = "";
    try {
      libs[source] = await api.uploadLibrary(source, file);
      selected = [];
      return null;
    } catch (e) {
      return importErrorText(e);
    } finally {
      uploading = false;
    }
  }

  async function pickFile(e: Event) {
    const f = (e.currentTarget as HTMLInputElement).files?.[0];
    (e.currentTarget as HTMLInputElement).value = "";
    if (f) uploadError = (await upload(f)) ?? "";
  }

  async function forget() {
    try {
      await api.forgetImportLibrary(source);
    } catch {
      /* the list is shown again either way */
    }
    libs[source] = null;
    load(source, true);
  }

  export async function submit() {
    if (!chosen.length || busy) return;
    busy = true;
    error = "";
    progress = { done: 0, total: chosen.length };
    const made: { playlistId: number; name: string }[] = [];
    let failedCount = 0;
    let lastError = "";
    const settled: string[] = [];
    for (const s of chosen) {
      const fav = isFav(s);
      const likes = fav && likeSongs;
      try {
        const r = await api.importPlaylist({
          provider: source,
          ref: s.ref,
          name: importName(s),
          sync: mode !== "archive" && sync,
          fetchMissing: canFetch && fetchMissing,
          likeSongs: likes,
          alsoPlaylist: likes ? alsoPlaylist : true,
          favorites: fav,
        });
        made.push({ playlistId: r.playlistId, name: importName(s) });
        settled.push(s.ref);
      } catch (err) {
        failedCount++;
        lastError = importErrorText(err);
      }
      progress = { done: made.length + failedCount, total: chosen.length };
    }
    busy = false;
    progress = null;
    // Imported lists are marked; an uploaded list may be imported again later, so it stays tickable.
    load(source, true);
    if (failedCount === 0) {
      if (made.length === 1 && made[0].playlistId) ondone(made[0].playlistId, made[0].name);
      else ondoneMany(made.length);
      return;
    }
    selected = selected.filter((r) => !settled.includes(r));
    error = `${m.sp_partial({ count: String(failedCount) })} ${lastError}`;
  }

  // ---- the guides ----
  const deezerSteps = $derived<Step[]>([
    { title: m.dz_g1_title(), text: m.dz_g1_text(), link: { href: "https://www.deezer.com", label: m.dz_g1_open() } },
    { title: m.dz_g2_title(), text: m.dz_g2_text(), hint: m.dz_g2_hint() },
    { title: m.dz_g3_title(), text: m.dz_g3_text(), hint: m.dz_g3_hint() },
    { title: m.dz_g4_title(), text: m.dz_g4_text(), items: [m.dz_g4_a(), m.dz_g4_b()], hint: m.dz_g4_hint() },
  ]);
  const takeoutSteps = $derived<Step[]>([
    { title: m.tk_g1_title(), text: m.tk_g1_text(), link: { href: "https://takeout.google.com", label: m.tk_g1_open() } },
    { title: m.tk_g2_title(), text: m.tk_g2_text(), items: [m.tk_g2_a(), m.tk_g2_b(), m.tk_g2_c(), m.tk_g2_d()], hint: m.tk_g_names() },
    { title: m.tk_g3_title(), text: m.tk_g3_text(), items: [m.tk_g3_a(), m.tk_g3_b()], hint: m.tk_g3_hint() },
    { title: m.tk_g4_title(), text: m.tk_g4_text(), hint: m.tk_g4_hint() },
  ]);

  async function guideProfile(v: string | File) {
    const err = await connectProfile(v as string);
    if (!err) guide = null;
    return err;
  }
  async function guideUpload(v: string | File) {
    const err = await upload(v as File);
    if (!err) guide = null;
    return err;
  }

  const kindIcon = (s: LibrarySource) => (s.kind === "favorites" ? "heart" : s.kind === "library" ? "headphones" : "disc");
  const empty = $derived(mode === "archive" ? m.lib_empty_archive() : m.sp_empty());
</script>

{#if providers.length > 1}
  <div class="seg" role="group" aria-label={m.lib_source_label()}>
    {#each providers as p (p.id)}
      <button type="button" aria-pressed={source === p.id} onclick={() => choose(p.id)}>{p.name}</button>
    {/each}
  </div>
{/if}

{#if failed[source]}
  <p class="error" role="alert">{failed[source]}</p>
  {#if mode === "profile"}
    <button type="button" class="btn btn-secondary start" onclick={forget}>{m.dz_other_profile()}</button>
  {/if}
{:else if lib === null || lib === undefined}
  <p class="muted note plain" role="status">{m.sp_loading()}</p>
{:else if !lib.connected || editingProfile}
  <!-- Nothing connected yet -->
  {#if mode === "account"}
    <div class="teaser">
      <span class="t-icon" aria-hidden="true"><Icon name="heart" size={22} /></span>
      <span class="opt-text">
        <span class="opt-title">{m.sp_teaser_title()}</span>
        <span class="muted note">{m.sp_teaser_text()}</span>
      </span>
      <button type="button" class="btn btn-secondary" onclick={() => (guide = "spotify")}>{m.sp_teaser_button()}</button>
    </div>
  {:else if mode === "profile"}
    <form class="field" onsubmit={submitProfile}>
      <label for="lib-profile">{m.dz_label()}</label>
      <input
        id="lib-profile"
        bind:value={profileLink}
        type="text"
        inputmode="url"
        autocomplete="off"
        autocapitalize="off"
        spellcheck="false"
        placeholder={m.dz_placeholder()}
        aria-invalid={profileError ? "true" : undefined}
      />
      <p class="note muted" class:bad={!!profileError} role={profileError ? "alert" : undefined}>{profileError || m.dz_note()}</p>
      <div class="row">
        <button type="submit" class="btn btn-primary" disabled={!profileLink.trim() || profileBusy}>{profileBusy ? m.dz_busy() : m.dz_submit()}</button>
        <button type="button" class="btn btn-secondary" onclick={() => (guide = "deezer")}>{m.guide_open()}</button>
        {#if editingProfile}<button type="button" class="btn btn-quiet" onclick={() => (editingProfile = false)}>{m.cancel()}</button>{/if}
      </div>
    </form>
  {:else}
    <div class="field">
      <p class="note plain">{m.tk_intro()}</p>
      <p class="note muted plain">{m.tk_privacy()}</p>
      {#if uploadError}<p class="error" role="alert">{uploadError}</p>{/if}
      <div class="row">
        <button type="button" class="btn btn-primary" disabled={uploading} onclick={() => fileInput?.click()}>
          <Icon name="upload" size={16} />{uploading ? m.tk_uploading() : m.tk_upload()}
        </button>
        <button type="button" class="btn btn-secondary" onclick={() => (guide = "ytmusic")}>{m.guide_open()}</button>
      </div>
    </div>
  {/if}
{:else}
  <div class="who">
    <span class="avatar" aria-hidden="true">
      {#if lib.imageUrl}<img src={lib.imageUrl} alt="" referrerpolicy="no-referrer" />{:else}<Icon name="user" size={18} />{/if}
    </span>
    <span class="who-text">
      <span class="who-name">{lib.account || prov?.name}</span>
      {#if mode === "archive" && lib.uploadedAt}<span class="muted small">{m.tk_uploaded({ date: day(lib.uploadedAt) })}</span>{/if}
    </span>
    {#if mode === "profile"}
      <button type="button" class="btn btn-quiet" onclick={() => (editingProfile = true)}>{m.dz_other_profile()}</button>
    {:else if mode === "archive"}
      <button type="button" class="btn btn-quiet" disabled={uploading} onclick={() => fileInput?.click()}>
        <Icon name="upload" size={16} />{uploading ? m.tk_uploading() : m.tk_new_upload()}
      </button>
    {/if}
  </div>
  {#if uploadError}<p class="error" role="alert">{uploadError}</p>{/if}

  <ul class="plist">
    {#each lib.sources as s (s.ref)}
      {@const on = selected.includes(s.ref)}
      <li>
        <label class="prow" class:off={!pickable(s)}>
          <input
            type="checkbox"
            class="visually-hidden"
            checked={on}
            disabled={!pickable(s) || busy}
            aria-label={m.sp_select_row({ name: rowName(s) })}
            onchange={(e) => toggle(s.ref, e.currentTarget.checked)}
          />
          <span class="box" class:on aria-hidden="true">{#if on}<Icon name="check" size={16} />{/if}</span>
          <span class="pcover" class:liked={isFav(s)} aria-hidden="true">
            {#if s.imageUrl && !isFav(s)}<img src={s.imageUrl} alt="" loading="lazy" referrerpolicy="no-referrer" />{:else}<Icon name={isFav(s) ? "heart" : kindIcon(s)} size={22} />{/if}
          </span>
          <span class="ptext">
            <span class="pname">{rowName(s)}</span>
            <span class="muted pmeta num">{m.track_count({ count: String(s.trackCount) })}</span>
            {#if s.imported && s.updatable}<StatusChip tone="info" label={m.lib_update()} />{:else if s.imported}<StatusChip tone="ok" label={m.sp_already()} />{:else if !s.importable}<StatusChip tone="wait" label={mode === "account" ? m.sp_foreign() : m.lib_private()} />{/if}
          </span>
        </label>
        {#if on && mode === "archive" && s.kind !== "library"}
          <label class="favfix">
            <input type="checkbox" checked={isFav(s)} onchange={(e) => (favOverride[s.ref] = e.currentTarget.checked)} />
            <span>{m.tk_is_fav()}</span>
          </label>
        {/if}
      </li>
    {:else}
      <li class="muted note plain">{empty}</li>
    {/each}
  </ul>
  {#if hasForeign && mode === "account"}<p class="muted note plain">{m.sp_foreign_hint()}</p>{/if}
  {#if lib.skippedCount > 0}
    <p class="muted note plain">{m.tk_skipped({ count: String(lib.skippedCount), names: lib.skipped.join(", ") })}</p>
  {/if}
  {#if lib.truncated}<p class="muted note plain">{m.tk_truncated()}</p>{/if}

  <div class="options">
    {#if anyFav}
      <div class="opt">
        <span class="opt-text">
          <span class="opt-title" id="lib-like">{m.lib_like()}</span>
          <span class="muted note">{m.lib_like_hint()}</span>
        </span>
        <Switch checked={likeSongs} labelledby="lib-like" onchange={(on) => (likeSongs = on)} />
      </div>
      <div class="opt">
        <span class="opt-text">
          <span class="opt-title" id="lib-also">{m.lib_also()}</span>
        </span>
        <Switch checked={!likeSongs || alsoPlaylist} disabled={!likeSongs} labelledby="lib-also" onchange={(on) => (alsoPlaylist = on)} />
      </div>
    {/if}
    {#if canFetch}
      <div class="opt">
        <span class="opt-text">
          <span class="opt-title" id="lib-fetch">{m.pimport_fetch()}</span>
          <span class="muted note">{m.pimport_fetch_hint()}</span>
        </span>
        <Switch checked={fetchMissing} labelledby="lib-fetch" onchange={(on) => (fetchMissing = on)} />
      </div>
    {/if}
    {#if mode !== "archive"}
      <div class="opt">
        <span class="opt-text">
          <span class="opt-title" id="lib-sync">{m.pimport_sync()}</span>
          <span class="muted note">{anyFav && likeSongs ? m.lib_sync_likes_hint() : m.sp_sync_hint()}</span>
        </span>
        <Switch checked={sync} labelledby="lib-sync" onchange={(on) => (sync = on)} />
      </div>
    {:else}
      <p class="muted note plain">{m.tk_nosync()}</p>
    {/if}
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
{/if}

<input bind:this={fileInput} class="visually-hidden" type="file" accept=".zip,.csv,application/zip,text/csv" tabindex="-1" aria-hidden="true" onchange={pickFile} />

{#if guide === "spotify"}
  <SpotifyWizard
    onclose={() => {
      guide = null;
      load(source, true);
    }}
    onpick={() => {
      guide = null;
      load(source, true);
    }}
    ondone={() => load(source, true)}
  />
{:else if guide === "deezer"}
  <GuideWizard
    title={m.dz_guide_title()}
    steps={deezerSteps}
    field={{ kind: "text", label: m.dz_g5_title(), placeholder: m.dz_placeholder(), submit: m.dz_submit(), busy: m.dz_busy(), hint: m.dz_note() }}
    onsubmit={guideProfile}
    onclose={() => (guide = null)}
  />
{:else if guide === "ytmusic"}
  <GuideWizard
    title={m.tk_guide_title()}
    steps={takeoutSteps}
    field={{ kind: "file", label: m.tk_g5_title(), placeholder: m.tk_choose(), accept: ".zip,.csv", submit: m.tk_upload(), busy: m.tk_uploading(), hint: m.tk_privacy() }}
    onsubmit={guideUpload}
    onclose={() => (guide = null)}
  />
{/if}

<style>
  .field {
    display: flex;
    flex-direction: column;
    gap: 8px;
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
  .small {
    font-size: 13px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .start {
    align-self: flex-start;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
    padding: 0 14px;
  }
  .who {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 48px;
  }
  .avatar {
    width: 36px;
    height: 36px;
    border-radius: 18px;
    flex-shrink: 0;
    overflow: hidden;
    background: var(--fj-alt-tint);
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .avatar img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .who-text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .who-name {
    font-weight: 600;
    overflow-wrap: anywhere;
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
  .plist {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .prow {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 64px;
    padding: 6px 10px;
    border-radius: 18px;
    cursor: pointer;
    font-weight: 400;
  }
  .prow:hover {
    background: var(--fj-bg);
  }
  .prow.off {
    cursor: default;
  }
  .prow.off:hover {
    background: transparent;
  }
  .prow:has(input:focus-visible) {
    outline: 2px solid var(--fj-text);
    outline-offset: 1px;
  }
  .favfix {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 44px;
    margin: 0 0 4px 46px;
    padding: 0 12px;
    font-weight: 500;
    font-size: 14px;
    cursor: pointer;
  }
  .favfix input {
    width: 20px;
    height: 20px;
    accent-color: var(--fj-block);
  }
  .box {
    width: 24px;
    height: 24px;
    border-radius: 8px;
    flex-shrink: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: var(--fj-track);
    color: var(--fj-on-block);
  }
  .box.on {
    background: var(--fj-block);
  }
  .prow.off .box {
    opacity: 0.45;
  }
  .pcover {
    width: 48px;
    height: 48px;
    flex-shrink: 0;
    border-radius: 10px;
    background: var(--fj-alt-tint);
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
    overflow: hidden;
  }
  .pcover.liked {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .pcover img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .ptext {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
  }
  .pname {
    font-weight: 600;
    font-size: 15px;
    overflow-wrap: anywhere;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .prow.off .ptext {
    opacity: 0.7;
  }
  .pmeta {
    font-size: 13.5px;
  }
  .teaser {
    display: flex;
    align-items: center;
    gap: 14px;
    flex-wrap: wrap;
    padding: 14px;
    border-radius: 18px;
    background: var(--fj-alt-tint);
  }
  .teaser .opt-text {
    flex: 1 1 200px;
  }
  .t-icon {
    width: 44px;
    height: 44px;
    border-radius: 22px;
    flex-shrink: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--fj-block);
    color: var(--fj-on-block);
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
