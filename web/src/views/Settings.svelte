<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, accountError, ApiError, type AppPassword } from "../lib/api";
  import { findNativeApp } from "../lib/player/nativeBridge";
  import { cast } from "../lib/cast.svelte";
  import { downloads } from "../lib/downloads.svelte";
  import HomeAssistantCard from "../components/account/HomeAssistantCard.svelte";
  import SecurityCards from "../components/account/SecurityCards.svelte";
  import OfflineNotice from "../components/ui/OfflineNotice.svelte";
  import { prefs, themes, themeNames, themeSwatch } from "../lib/prefs.svelte";
  import type { SettingsSection } from "../lib/router.svelte";
  import { requests } from "../lib/requests.svelte";
  import { session } from "../lib/session.svelte";
  import { toast } from "../lib/toast.svelte";
  import { qualities, streaming, type Quality } from "../lib/stream.svelte";
  import Icon, { type IconName } from "../components/ui/Icon.svelte";
  import GuideWizard, { type Step } from "../components/ui/GuideWizard.svelte";
  import AndroidApp from "../components/player/AndroidApp.svelte";
  import CarSettings from "../components/player/CarSettings.svelte";
  import DownloadSettings from "../components/player/DownloadSettings.svelte";
  import SpotifySettings from "../components/playlists/SpotifySettings.svelte";
  import SectionShell from "../components/ui/SectionShell.svelte";
  import Switch from "../components/ui/Switch.svelte";
  import UserAvatar from "../components/shell/UserAvatar.svelte";
  import AvatarDialog from "../components/shell/AvatarDialog.svelte";

  let { section }: { section: SettingsSection } = $props();

  const sections = $derived<{ id: SettingsSection; label: string; icon: IconName }[]>([
    { id: "profile", label: m.profile_section(), icon: "user" },
    { id: "appearance", label: m.appearance_section(), icon: "palette" },
    { id: "playback", label: m.playback_section(), icon: "headphones" },
    ...(downloads.available ? [{ id: "downloads" as const, label: m.off_tab(), icon: "download" as const }] : []),
    { id: "password", label: m.password_section(), icon: "lock" },
    { id: "apps", label: m.apps_section(), icon: "phone" },
    { id: "spotify", label: m.sp_section(), icon: "link" },
  ]);
  // A browser has no downloads; the app says in a moment that it has.
  const active = $derived(section === "downloads" && !findNativeApp() ? "profile" : section);

  const qualityText: Record<Quality, () => [string, string]> = {
    original: () => [m.quality_original(), m.quality_original_hint()],
    max: () => [m.quality_max(), m.quality_max_hint()],
    high: () => [m.quality_high(), m.quality_high_hint()],
    normal: () => [m.quality_normal(), m.quality_normal_hint()],
    low: () => [m.quality_low(), m.quality_low_hint()],
  };

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));

  // Suggestions in playlists (per profile, stored on the server)
  const blendLevels = $derived([m.blend_off(), m.blend_few(), m.blend_some(), m.blend_many()]);
  async function setBlend(level: number) {
    if (!session.user || session.user.playlistBlend === level) return;
    const before = session.user;
    session.user = { ...before, playlistBlend: level };
    try {
      session.user = await api.setPlaylistBlend(level);
    } catch {
      session.user = before;
      toast.show(m.blend_saved_failed());
    }
  }

  // Profile
  let displayName = $state(session.user?.displayName ?? "");
  let profileMsg = $state("");
  async function saveProfile(e: SubmitEvent) {
    e.preventDefault();
    try {
      session.user = await api.updateMe(displayName);
      profileMsg = m.saved();
    } catch (err) {
      profileMsg = m[accountError(err)]();
    }
  }

  // Profile picture
  let avatarInput = $state<HTMLInputElement>();
  let avatarButton = $state<HTMLButtonElement>();
  let avatarFile = $state<File | null>(null);
  let avatarBusy = $state(false);
  function pickAvatar(e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    avatarFile = input.files?.[0] ?? null;
    input.value = ""; // so that choosing the same file again fires "change"
  }
  function closeAvatar() {
    avatarFile = null;
    avatarButton?.focus();
  }
  async function removeAvatar() {
    avatarBusy = true;
    try {
      session.user = await api.deleteAvatar();
      avatarButton?.focus();
    } catch {
      toast.show(m.avatar_remove_failed());
    }
    avatarBusy = false;
  }

  // Playback: loading new music for the mixes
  let fetchBusy = $state(false);
  let castGuide = $state(false);
  // "So richtest du Chromecast ein": needs HTTPS, so the steps are about that.
  const castSteps = $derived<Step[]>([
    { title: m.cast_g1_title(), text: m.cast_g1_text(), items: [m.cast_g1_a(), m.cast_g1_b()], hint: m.cast_g1_hint() },
    { title: m.cast_g2_title(), text: m.cast_g2_text() },
    { title: m.cast_g3_title(), text: m.cast_g3_text(), hint: m.cast_g3_hint() },
  ]);
  $effect(() => {
    if (active === "playback" && !downloads.offline) requests.loadInfo();
  });
  const canFetch = $derived(requests.info?.autoFetch === true);
  async function setFetch(on: boolean) {
    fetchBusy = true;
    try {
      session.user = await api.setDiscoveryFetch(on);
    } catch {
      toast.show(m.error_generic());
    }
    fetchBusy = false;
  }

  // Password
  let current = $state("");
  let next = $state("");
  let passwordMsg = $state("");
  let passkeyCount = $state(0);
  async function savePassword(e: SubmitEvent) {
    e.preventDefault();
    try {
      await api.changePassword(current, next);
      current = next = "";
      // Passkeys are not tied to the password, so one somebody else added stays.
      passwordMsg = [m.password_changed(), m.app_passwords_revoked(), ...(passkeyCount > 0 ? [m.password_passkeys_stay()] : [])].join(" ");
    } catch (err) {
      passwordMsg = err instanceof ApiError && err.status === 403 ? m.wrong_current_password() : m[accountError(err)]();
    }
  }


  // Apps (Subsonic app passwords)
  let appList = $state<AppPassword[]>([]);
  let appMax = $state(20);
  let appName = $state("");
  let appMsg = $state("");
  let newSecret = $state<{ name: string; secret: string } | null>(null);
  let confirmRevoke = $state<number | null>(null);
  const serverUrl = typeof window === "undefined" ? "" : window.location.origin;
  const loadApps = () =>
    api
      .appPasswords()
      .then((r) => ((appList = r.items), (appMax = r.max)))
      .catch(() => (appMsg = m.error_generic()));
  $effect(() => {
    if (active === "apps" && !downloads.offline) loadApps();
    else newSecret = null; // a secret is never kept around after leaving the section
  });
  async function createApp(e: SubmitEvent) {
    e.preventDefault();
    try {
      const created = await api.createAppPassword(appName.trim());
      newSecret = { name: created.name, secret: created.secret };
      appName = "";
      appMsg = "";
      await loadApps();
    } catch (err) {
      appMsg = err instanceof ApiError && err.status === 400 ? m.apps_name_invalid() : err instanceof ApiError && err.status === 409 ? m.apps_limit({ max: String(appMax) }) : m.error_generic();
    }
  }
  async function revokeApp(a: AppPassword) {
    try {
      await api.revokeAppPassword(a.id);
      confirmRevoke = null;
      appMsg = "";
      await loadApps();
    } catch {
      appMsg = m.error_generic();
    }
  }
  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      toast.show(m.apps_copied());
    } catch {
      /* no clipboard access (plain HTTP): the text can still be selected */
    }
  }
</script>

<SectionShell title={m.settings()} base="/settings" {sections} {active}>
    <!-- The Spotify card and the downloads bring their own styles. -->
    <div style:display="contents" class:form-cards={active !== "spotify" && active !== "downloads"}>
      {#if downloads.offline && (active === "profile" || active === "password" || active === "spotify")}
        <OfflineNotice inline />
      {:else if active === "profile" && session.user}
        <section class="card">
          <div class="identity">
            <UserAvatar user={session.user} size={88} />
            <div>
              <h2>{session.user.displayName}</h2>
              <p class="muted">
                {session.user.username} · {session.user.role === "admin" ? m.role_admin() : m.role_user()}
              </p>
            </div>
          </div>
          <div class="row">
            <input bind:this={avatarInput} type="file" accept="image/*" hidden onchange={pickAvatar} />
            <button bind:this={avatarButton} type="button" class="btn btn-secondary" onclick={() => avatarInput?.click()}>
              <Icon name="upload" size={16} />{session.user.avatarRev > 0 ? m.avatar_change() : m.avatar_upload()}
            </button>
            {#if session.user.avatarRev > 0}
              <button type="button" class="btn btn-quiet" disabled={avatarBusy} onclick={removeAvatar}>{m.avatar_remove()}</button>
            {/if}
          </div>
          <form onsubmit={saveProfile}>
            <label>
              <span>{m.display_name()}</span>
              <input bind:value={displayName} maxlength="64" autocomplete="name" />
              <small class="muted">{m.username_fixed()}</small>
            </label>
            <div class="row">
              <button type="submit" class="btn btn-primary">{m.save()}</button>
              {#if profileMsg}<span class="muted" role="status">{profileMsg}</span>{/if}
            </div>
          </form>
        </section>
      {:else if active === "appearance"}
        <section class="card">
          <h2>{m.appearance_section()}</h2>
          <fieldset>
            <legend>{m.theme_label()}</legend>
            <div class="choices">
              {#each themes as t (t)}
                <button type="button" class="choice" aria-pressed={prefs.theme === t} onclick={() => prefs.setTheme(t)}>
                  <span class="swatch" style:background={themeSwatch[t]} aria-hidden="true"></span>
                  {themeNames[t]}
                </button>
              {/each}
            </div>
          </fieldset>
          <fieldset>
            <legend>{m.mode_label()}</legend>
            <div class="choices">
              <button type="button" class="choice" aria-pressed={prefs.modeChoice === "system"} onclick={() => prefs.setMode("system")}>
                <Icon name="tv" />{m.mode_system()}
              </button>
              <button type="button" class="choice" aria-pressed={prefs.modeChoice === "light"} onclick={() => prefs.setMode("light")}>
                <Icon name="sun" />{m.mode_light()}
              </button>
              <button type="button" class="choice" aria-pressed={prefs.modeChoice === "dark"} onclick={() => prefs.setMode("dark")}>
                <Icon name="moon" />{m.mode_dark()}
              </button>
            </div>
          </fieldset>
          <fieldset>
            <legend>{m.language_label()}</legend>
            <div class="choices">
              <button type="button" class="choice" aria-pressed={prefs.locale === "de"} onclick={() => prefs.setLocale("de")}>Deutsch</button>
              <button type="button" class="choice" aria-pressed={prefs.locale === "en"} onclick={() => prefs.setLocale("en")}>English</button>
            </div>
          </fieldset>
          <div class="setting">
            <div class="text">
              <strong id="lossless-tags">{m.lossless_tags_label()}</strong>
              <small class="muted">{m.lossless_tags_hint()}</small>
            </div>
            <Switch checked={prefs.losslessTags} labelledby="lossless-tags" onchange={(on) => prefs.setLosslessTags(on)} />
          </div>
        </section>
      {:else if active === "playback"}
        <section class="card">
          <h2>{m.playback_section()}</h2>
          <fieldset>
            <legend>{m.quality_label()}</legend>
            <div class="options">
              {#each qualities as q (q)}
                {@const [label, hint] = qualityText[q]()}
                <label class="option" class:on={streaming.quality === q}>
                  <input
                    type="radio"
                    name="quality"
                    value={q}
                    checked={streaming.quality === q}
                    disabled={q !== "original" && !streaming.available}
                    onchange={() => streaming.setQuality(q)}
                  />
                  <span><strong>{label}</strong><small class="muted">{hint}</small></span>
                </label>
              {/each}
            </div>
            <small class="muted">{streaming.available ? m.quality_device() : m.transcode_unavailable()}</small>
          </fieldset>
        </section>
        <!-- The app's WebView has neither Cast nor AirPlay; it has the car. -->
        {#if findNativeApp()}
          <CarSettings />
        {:else}
          <section class="card">
            <h2><Icon name="cast" size={20} /> {m.cast_title()}</h2>
            {#if cast.chromium}
              <label class="option" class:on={cast.enabled && cast.supported}>
                <input
                  type="checkbox"
                  checked={cast.enabled && cast.supported}
                  disabled={!cast.supported}
                  onchange={(e) => cast.setEnabled(e.currentTarget.checked)}
                />
                <span>
                  <strong>{m.cast_switch_label()}</strong>
                  <small class="muted">{m.cast_switch_hint()}</small>
                </span>
              </label>
              {#if cast.needsHttps}
                <p class="muted note">{m.cast_https_needed()}</p>
                <div class="row">
                  <button type="button" class="btn btn-secondary" onclick={() => (castGuide = true)}>{m.cast_guide_open()}</button>
                </div>
              {:else if cast.localAddress}
                <p class="muted note">{m.cast_local_hint()}</p>
              {/if}
            {/if}
            <p class="muted note">{m.cast_airplay_note()}</p>
          </section>
        {/if}
        {#if session.user && !downloads.offline}
          <section class="card">
            <h2><Icon name="sparkle" size={20} /> {m.blend_label()}</h2>
            <fieldset>
              <legend class="visually-hidden">{m.blend_label()}</legend>
              <div class="choices">
                {#each blendLevels as label, i (i)}
                  <button type="button" class="choice" aria-pressed={session.user.playlistBlend === i} onclick={() => setBlend(i)}>{label}</button>
                {/each}
              </div>
              <small class="muted">{m.blend_hint()}</small>
            </fieldset>
          </section>
          <section class="card">
            <h2><Icon name="thumbdown" size={20} /> {m.disliked_title()}</h2>
            <p class="muted note">{m.disliked_lead()}</p>
            <div class="row">
              <a class="btn btn-secondary" href="/disliked">{m.disliked_show()}</a>
            </div>
          </section>
          {#if requests.usable}
            <section class="card">
              <h2>{m.nav_discover()}</h2>
              <label class="option" class:on={canFetch && session.user.discoveryFetch}>
                <input
                  type="checkbox"
                  checked={canFetch && session.user.discoveryFetch}
                  disabled={!canFetch || fetchBusy}
                  onchange={(e) => setFetch(e.currentTarget.checked)}
                />
                <span>
                  <strong>{m.fetch_label()}</strong>
                  <small class="muted">{canFetch ? m.fetch_hint() : m.fetch_unavailable()}</small>
                </span>
              </label>
            </section>
          {/if}
        {/if}
      {:else if active === "downloads"}
        {#if downloads.available}<DownloadSettings />{/if}
      {:else if active === "password"}
        <section class="card">
          <h2>{m.change_password()}</h2>
          <form onsubmit={savePassword}>
            <label><span>{m.current_password()}</span><input type="password" bind:value={current} autocomplete="current-password" required /></label>
            <label>
              <span>{m.new_password()}</span>
              <input type="password" bind:value={next} autocomplete="new-password" minlength="8" required />
              <small class="muted">{m.password_hint()}</small>
            </label>
            <div class="row">
              <button type="submit" class="btn btn-primary">{m.save()}</button>
              {#if passwordMsg}<span class="muted" role="status">{passwordMsg}</span>{/if}
            </div>
          </form>
        </section>
        <SecurityCards bind:passkeyCount />
      {:else if active === "spotify"}
        <SpotifySettings />
      {:else if active === "apps" && session.user}
        <AndroidApp />
        {#if downloads.offline}
          <OfflineNotice inline />
        {:else}
        <section class="card">
          <h2>{m.apps_section()}</h2>
          <p class="muted">{m.apps_intro()}</p>
          <div class="connect">
            <div class="copyfield">
              <span class="label">{m.apps_server_url()}</span>
              <span class="value num">{serverUrl}</span>
              <button type="button" class="btn btn-quiet" onclick={() => copy(serverUrl)}><Icon name="copy" />{m.apps_copy()}</button>
            </div>
            <div class="copyfield">
              <span class="label">{m.username()}</span>
              <span class="value num">{session.user.username}</span>
              <button type="button" class="btn btn-quiet" onclick={() => copy(session.user!.username)}><Icon name="copy" />{m.apps_copy()}</button>
            </div>
          </div>
        </section>
        <section class="card">
          <h2>{m.apps_list_title()}</h2>
          {#if newSecret}
            <div class="secret" role="status">
              <strong>{m.apps_new_title()} · {newSecret.name}</strong>
              <div class="secret-row">
                <code class="secret-value" data-testid="app-secret">{newSecret.secret}</code>
                <button type="button" class="btn btn-primary" onclick={() => copy(newSecret!.secret)}><Icon name="copy" />{m.apps_copy()}</button>
              </div>
              <small>{m.apps_new_hint()}</small>
              <div class="row">
                <button type="button" class="btn btn-quiet" onclick={() => (newSecret = null)}>{m.apps_done()}</button>
              </div>
            </div>
          {/if}
          {#if appList.length === 0}
            <p class="muted">{m.apps_empty()}</p>
          {:else}
            <ul class="apps">
              {#each appList as a (a.id)}
                <li>
                  <span class="who">
                    <strong>{a.name}</strong>
                    <span class="muted small">
                      {m.apps_created({ date: dateFmt.format(new Date(a.createdAt)) })} · {a.lastUsedAt ? m.apps_last_used({ date: dateFmt.format(new Date(a.lastUsedAt)) }) : m.apps_never_used()}
                    </span>
                  </span>
                  {#if confirmRevoke !== a.id}
                    <button type="button" class="btn btn-quiet" aria-label={`${m.apps_revoke()}: ${a.name}`} onclick={() => (confirmRevoke = a.id)}>{m.apps_revoke()}</button>
                  {:else}
                    <div class="inline">
                      <p class="small">{m.apps_revoke_confirm({ name: a.name })}</p>
                      <div class="row">
                        <button type="button" class="btn btn-primary" onclick={() => revokeApp(a)}>{m.apps_revoke()}</button>
                        <button type="button" class="btn btn-quiet" onclick={() => (confirmRevoke = null)}>{m.cancel()}</button>
                      </div>
                    </div>
                  {/if}
                </li>
              {/each}
            </ul>
          {/if}
          <form onsubmit={createApp}>
            <label>
              <span>{m.apps_name_label()}</span>
              <input bind:value={appName} maxlength="64" required autocomplete="off" placeholder={m.apps_name_placeholder()} />
            </label>
            <div class="row">
              <button type="submit" class="btn btn-primary" disabled={!appName.trim() || appList.length >= appMax}>{m.apps_create()}</button>
              {#if appList.length >= appMax}<span class="muted" role="status">{m.apps_limit({ max: String(appMax) })}</span>{/if}
              {#if appMsg}<span class="muted" role="status">{appMsg}</span>{/if}
            </div>
          </form>
        </section>
        <HomeAssistantCard />
        {/if}
      {/if}
    </div>
</SectionShell>

{#if castGuide}
  <GuideWizard title={m.cast_guide_title()} steps={castSteps} onclose={() => (castGuide = false)} />
{/if}
{#if avatarFile}
  <AvatarDialog file={avatarFile} onclose={closeAvatar} />
{/if}

<style>
  .identity {
    display: flex;
    align-items: center;
    gap: 18px;
  }
  .identity > div {
    min-width: 0;
    overflow-wrap: anywhere;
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
  .swatch {
    width: 18px;
    height: 18px;
    border-radius: 9px;
  }
  .connect {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .copyfield {
    display: grid;
    grid-template-columns: minmax(0, 150px) minmax(0, 1fr) auto;
    align-items: center;
    gap: 12px;
    background: var(--fj-bg);
    border-radius: 18px;
    padding: 6px 6px 6px 18px;
  }
  .copyfield .label {
    font-size: 14px;
    font-weight: 600;
  }
  .copyfield .value {
    overflow-wrap: anywhere;
    user-select: all;
  }
  .secret {
    background: var(--fj-tint);
    border-radius: 18px;
    padding: 18px 20px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .secret-row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .secret-value {
    flex: 1 1 220px;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 20px;
    letter-spacing: 0.06em;
    background: var(--fj-surface);
    border-radius: 14px;
    padding: 10px 16px;
    user-select: all;
    overflow-wrap: anywhere;
  }
  .apps {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .apps li {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
    gap: 14px;
    padding: 12px 0;
    border-top: 1px solid var(--fj-line);
  }
  .apps .inline {
    grid-column: auto;
  }

  @media (max-width: 720px) {
    .copyfield {
      grid-template-columns: minmax(0, 1fr) auto;
      padding: 10px 6px 10px 16px;
    }
    .copyfield .label {
      grid-column: 1 / -1;
    }
  }
</style>
