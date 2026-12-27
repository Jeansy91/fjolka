<script lang="ts">
  // One theme playlist: collage, name, the genres it matched, and its songs
  // with the reason each one is in it.
  import { m } from "../lib/paraglide/messages.js";
  import { api, type ThemeDetail } from "../lib/api";
  import { ago, duration } from "../lib/format";
  import { player } from "../lib/player.svelte";
  import { prefs } from "../lib/prefs.svelte";
  import { reasonText } from "../lib/reasons";
  import { router } from "../lib/router.svelte";
  import { toast } from "../lib/toast.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import MixCover from "../components/discover/MixCover.svelte";
  import Modal from "../components/ui/Modal.svelte";
  import IconPicker from "../components/discover/IconPicker.svelte";
  import ThemeIcon from "../components/discover/ThemeIcon.svelte";
  import TrackRow from "../components/library/TrackRow.svelte";
  import { downloads } from "../lib/downloads.svelte";
  import DownloadButton from "../components/library/DownloadButton.svelte";
  import OfflineNotice from "../components/ui/OfflineNotice.svelte";

  let { id }: { id: number } = $props();

  let theme = $state<ThemeDetail | null>(null);
  let status = $state<"loading" | "ok" | "missing" | "error">("loading");
  let reload = $state(0);
  let refreshing = $state(false);
  let menuOpen = $state(false);
  let menuRoot = $state<HTMLDivElement>();
  let editing = $state(false);
  let saving = $state(false);
  let editError = $state("");
  let deleting = $state(false);
  let newName = $state("");
  /** The icon picked in the dialog; null = the fitting one. */
  let newIcon = $state<string | null>(null);
  let savedPlaylist = $state<number | null>(null);

  $effect(() => {
    reload;
    const ctrl = new AbortController();
    status = "loading";
    savedPlaylist = null;
    api
      .theme(id, ctrl.signal)
      .then((d) => {
        theme = d;
        status = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        status = e.status === 404 ? "missing" : "error";
      });
    return () => ctrl.abort();
  });

  const tracks = $derived(theme?.tracks.map((t) => t.track) ?? []);
  const context = $derived(`theme:${id}`);
  const custom = $derived(theme?.kind === "custom");
  const today = $derived(theme ? new Date(theme.refreshedAt).toDateString() === new Date().toDateString() : false);

  async function act<T>(fn: () => Promise<T>): Promise<T | undefined> {
    try {
      return await fn();
    } catch {
      toast.show(m.theme_action_failed());
    }
  }

  async function refresh() {
    if (refreshing) return;
    refreshing = true;
    try {
      theme = await api.refreshTheme(id);
      savedPlaylist = null;
    } catch {
      toast.show(m.theme_refresh_failed());
    } finally {
      refreshing = false;
    }
  }

  function edit() {
    if (!theme) return;
    newName = theme.name;
    newIcon = theme.iconChosen ? (theme.icon ?? null) : null;
    editError = "";
    editing = true;
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    const n = newName.trim();
    if (!n || !theme || saving) return;
    // Only what changed is sent; an empty icon goes back to the fitting one.
    const changes: { name?: string; icon?: string } = {};
    if (n !== theme.name) changes.name = n;
    if (newIcon !== (theme.iconChosen ? (theme.icon ?? null) : null)) changes.icon = newIcon ?? "";
    if (Object.keys(changes).length === 0) {
      editing = false;
      return;
    }
    saving = true;
    editError = "";
    try {
      const t = await api.updateTheme(id, changes);
      if (theme?.id === t.id) theme = { ...theme, name: t.name, icon: t.icon, iconAuto: t.iconAuto, iconChosen: t.iconChosen };
      editing = false;
    } catch {
      // The dialog stays with what was typed, unless the person has closed it meanwhile.
      if (editing) editError = m.theme_action_failed();
      else toast.show(m.theme_action_failed());
    } finally {
      saving = false;
    }
  }

  async function remove() {
    try {
      await api.deleteTheme(id);
      deleting = false;
      toast.show(m.theme_deleted());
      router.go("/");
    } catch {
      deleting = false;
      toast.show(m.theme_action_failed());
    }
  }

  async function toPlaylist() {
    const r = await act(() => api.themeToPlaylist(id));
    if (r) {
      savedPlaylist = r.playlistId;
      toast.show(m.theme_saved());
    }
  }

  async function keep() {
    const t = await act(() => api.keepTheme(id));
    if (t) {
      toast.show(m.theme_kept());
      router.go(`/themes/${t.id}`);
    }
  }

  function onfocusout(e: FocusEvent) {
    if (menuRoot && !menuRoot.contains(e.relatedTarget as Node | null)) menuOpen = false;
  }
</script>

{#if downloads.offline && (status === "missing" || status === "error")}
  <OfflineNotice />
{:else if status === "missing"}
  <div class="page gone">
    <h1 class="page-title">{m.theme_gone_title()}</h1>
    <p class="muted">{m.theme_gone_body()}</p>
    <a class="btn btn-secondary" href="/">{m.theme_to_discover()}</a>
  </div>
{:else if status === "error"}
  <div class="page">
    <p class="muted">{m.load_error()}</p>
    <button type="button" class="btn btn-secondary" onclick={() => reload++}>{m.retry()}</button>
  </div>
{:else if theme}
  <div class="page" data-palette={theme.palette}>
    <header class="head">
      <div class="art">
        <MixCover mix={theme} size="clamp(168px, 24vw, 260px)" radius="26px" />
        <span class="badge" aria-hidden="true"><ThemeIcon name={theme.icon} size={34} /></span>
      </div>
      <div class="info">
        <span class="kind muted">{custom ? m.theme_kind_custom() : m.theme_kind_genre()}</span>
        <h1 class="page-title">{theme.name}</h1>
        {#if theme.terms.length}
          <p class="byline">
            {#each theme.terms as t (t)}<span class="chip">{t}</span>{/each}
          </p>
        {:else if !custom}
          <p class="byline">{m.theme_lead_genre()}</p>
        {/if}
        <p class="muted meta num">
          {m.track_count({ count: String(theme.trackCount) })} · {duration(theme.durationMs)} ·
          {today ? m.theme_refreshed_today() : m.theme_refreshed_ago({ when: ago(theme.refreshedAt, prefs.locale) })}
        </p>
        <div class="actions">
          <button type="button" class="btn btn-primary" disabled={tracks.length === 0} onclick={() => player.playTracks(tracks, 0, context)}>
            <Icon name="play" size={16} />
            {m.play()}
          </button>
          <button type="button" class="btn btn-secondary" disabled={tracks.length === 0} onclick={() => player.shuffle(tracks, context)}>
            <Icon name="shuffle" size={16} />
            {m.shuffle()}
          </button>
          {#if !downloads.offline}
            <button type="button" class="btn btn-secondary" disabled={refreshing} onclick={refresh}>
              <Icon name="restore" size={16} />
              {m.theme_refresh()}
            </button>
          {/if}
          <div class="icons">
          <DownloadButton kind="theme" {id} name={theme.name} tint disabled={tracks.length === 0} />
          {#if !downloads.offline}
          <!-- svelte-ignore a11y_no_static_element_interactions (focus tracking only) -->
          <div class="menu-root" bind:this={menuRoot} {onfocusout} onkeydown={(e) => e.key === "Escape" && (menuOpen = false)}>
            <button
              type="button"
              class="icon-btn on-tint"
              aria-label={m.theme_menu()}
              aria-haspopup="menu"
              aria-expanded={menuOpen}
              onclick={() => (menuOpen = !menuOpen)}
            >
              <Icon name="dots" />
            </button>
            {#if menuOpen}
              <div class="menu card" role="menu">
                {#if custom}
                  <button
                    role="menuitem"
                    type="button"
                    onclick={() => {
                      menuOpen = false;
                      edit();
                    }}><Icon name="pencil" />{m.theme_rename()}</button
                  >
                {:else}
                  <button
                    role="menuitem"
                    type="button"
                    onclick={() => {
                      menuOpen = false;
                      keep();
                    }}><Icon name="heart" />{m.theme_keep()}</button
                  >
                {/if}
                <button
                  role="menuitem"
                  type="button"
                  disabled={tracks.length === 0}
                  onclick={() => {
                    menuOpen = false;
                    toPlaylist();
                  }}><Icon name="queue" />{m.theme_to_playlist()}</button
                >
                {#if custom}
                  <button
                    role="menuitem"
                    type="button"
                    onclick={() => {
                      menuOpen = false;
                      deleting = true;
                    }}><Icon name="close" />{m.theme_delete()}</button
                  >
                {/if}
              </div>
            {/if}
          </div>
          {/if}
          </div>
        </div>
        {#if savedPlaylist !== null}
          <p class="saved">
            <Icon name="check" size={16} />
            {m.theme_saved()}
            <a href={`/playlists/${savedPlaylist}`}>{m.theme_saved_open()}</a>
          </p>
        {/if}
      </div>
    </header>

    <ol class="tracks card" aria-label={m.mix_why()} class:dim={refreshing}>
      {#each theme.tracks as t, i (t.track.id)}
        <TrackRow track={t.track} dislike="generated" reason={reasonText(t.reason)} onplay={() => player.playTracks(tracks, i, context)} />
      {/each}
    </ol>
  </div>

  {#if editing}
    <Modal title={m.theme_rename_title()} width={440} onclose={() => (editing = false)}>
      <form id="theme-edit" onsubmit={save}>
        <!-- svelte-ignore a11y_autofocus (the dialog opens to change exactly this) -->
        <input bind:value={newName} required maxlength="200" autocomplete="off" autofocus aria-label={m.theme_name()} />
        <IconPicker bind:value={newIcon} auto={theme.iconAuto ?? "music"} />
      </form>
      {#snippet footer()}
        {#if editError}<p class="edit-error" role="alert">{editError}</p>{/if}
        <button type="button" class="btn btn-secondary" onclick={() => (editing = false)}>{m.cancel()}</button>
        <button type="submit" form="theme-edit" class="btn btn-primary" disabled={saving || !newName.trim()}>{m.save()}</button>
      {/snippet}
    </Modal>
  {/if}
  {#if deleting}
    <Modal title={m.theme_delete_title({ name: theme.name })} width={440} onclose={() => (deleting = false)}>
      <p class="muted body">{m.theme_delete_body()}</p>
      {#snippet footer()}
        <button type="button" class="btn btn-secondary" onclick={() => (deleting = false)}>{m.cancel()}</button>
        <button type="button" class="btn btn-primary" onclick={remove}>{m.playlist_delete_confirm()}</button>
      {/snippet}
    </Modal>
  {/if}
{:else}
  <div class="page" aria-busy="true"></div>
{/if}

<style>
  .head {
    --accent: var(--fj-block);
    display: flex;
    gap: 32px;
    align-items: flex-end;
    margin-bottom: 32px;
    padding: 20px;
    border-radius: 32px;
    background: color-mix(in srgb, var(--accent) 22%, var(--fj-surface));
  }
  [data-palette="1"] .head {
    --accent: var(--fj-alt);
  }
  [data-palette="2"] .head {
    --accent: color-mix(in srgb, var(--fj-block) 50%, var(--fj-alt));
  }
  [data-palette="3"] .head {
    --accent: color-mix(in srgb, var(--fj-block) 55%, var(--fj-text));
  }
  [data-palette="4"] .head {
    --accent: color-mix(in srgb, var(--fj-alt) 60%, var(--fj-text));
  }
  [data-palette="5"] .head {
    --accent: color-mix(in srgb, var(--fj-block) 40%, var(--fj-muted));
  }
  .art {
    position: relative;
  }
  .badge {
    position: absolute;
    left: 14px;
    top: 14px;
    width: 64px;
    height: 64px;
    border-radius: 20px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    display: flex;
    align-items: center;
    justify-content: center;
    pointer-events: none;
  }
  #theme-edit {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .edit-error {
    flex-basis: 100%;
    margin: 0;
    font-size: 14px;
  }
  .info {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .kind {
    font-size: 14px;
    font-weight: 600;
  }
  .byline {
    margin: 0;
    font-size: 15px;
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
  }
  .chip {
    padding: 2px 12px;
    border-radius: 14px;
    background: var(--fj-bg);
    font-size: 13px;
    font-weight: 600;
  }
  .meta {
    margin: 0;
    font-size: 15px;
  }
  .actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    align-items: center;
    margin-top: 6px;
  }
  .icons:empty {
    display: none;
  }
  .icons {
    display: flex;
    gap: 8px;
  }
  .menu-root {
    position: relative;
  }
  .menu {
    position: absolute;
    left: 0;
    top: 48px;
    min-width: 240px;
    padding: 6px;
    display: flex;
    flex-direction: column;
    z-index: 20;
    box-shadow: 0 16px 40px -16px rgb(0 0 0 / 0.35);
  }
  .menu button {
    height: 44px;
    padding: 0 12px;
    border: 0;
    border-radius: 12px;
    background: transparent;
    text-align: left;
    font-size: 15px;
    display: flex;
    align-items: center;
    gap: 12px;
    white-space: nowrap;
  }
  .menu button:hover,
  .menu button:focus-visible {
    background: var(--fj-tint);
  }
  .menu button:disabled {
    opacity: 0.5;
  }
  .saved {
    margin: 0;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    font-size: 14px;
    font-weight: 600;
  }
  .saved a {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .tracks {
    list-style: none;
    margin: 0;
    padding: 12px;
    transition: opacity 0.2s;
  }
  .tracks.dim {
    opacity: 0.55;
  }
  .gone {
    display: flex;
    flex-direction: column;
    gap: 12px;
    align-items: flex-start;
  }
  /* Phones: as much as possible in one line. */
  @media (max-width: 440px) {
    .head .actions {
      gap: 6px;
    }
    .head .actions .btn {
      padding: 0 12px;
    }
  }
  @media (max-width: 720px) {
    .head {
      flex-direction: column;
      align-items: stretch;
      gap: 18px;
      padding: 16px;
      border-radius: 26px;
    }
    .art {
      align-self: center;
    }
    .tracks {
      padding: 6px;
    }
  }
</style>
