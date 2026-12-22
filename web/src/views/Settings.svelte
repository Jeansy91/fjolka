<script lang="ts">
  import Select from "../components/Select.svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, accountError, ApiError, type AppPassword, COVER_MAX_SIZES, type ArtworkSettings, type CoverPreference, type DiscoverySettings, type DiscoveryStatus, type MetadataStatus, type RequestOverride, type RequestSettings, type Role, type ScanStatus, type Stats, type User } from "../lib/api";
  import { cast } from "../lib/cast.svelte";
  import { number } from "../lib/format";
  import { prefs, themes, themeNames, themeSwatch } from "../lib/prefs.svelte";
  import type { SettingsSection } from "../lib/router.svelte";
  import { requests } from "../lib/requests.svelte";
  import { session } from "../lib/session.svelte";
  import { toast } from "../lib/toast.svelte";
  import { qualities, streaming, type Quality } from "../lib/stream.svelte";
  import Icon, { type IconName } from "../components/Icon.svelte";
  import GuideWizard, { type Step } from "../components/GuideWizard.svelte";
  import CleanupSection from "../components/CleanupSection.svelte";
  import CoverCheckSection from "../components/CoverCheckSection.svelte";
  import DownloadsSettings from "../components/DownloadsSettings.svelte";
  import SpotifySettings from "../components/SpotifySettings.svelte";
  import RetouchCard from "../components/RetouchCard.svelte";

  let { section }: { section: SettingsSection } = $props();

  const sections = $derived(
    [
      { id: "profile", label: m.profile_section(), icon: "user", admin: false },
      { id: "appearance", label: m.appearance_section(), icon: "palette", admin: false },
      { id: "playback", label: m.playback_section(), icon: "headphones", admin: false },
      { id: "password", label: m.password_section(), icon: "lock", admin: false },
      { id: "apps", label: m.apps_section(), icon: "phone", admin: false },
      { id: "spotify", label: m.sp_section(), icon: "link", admin: false },
      { id: "library", label: m.library_section(), icon: "disc", admin: true },
      { id: "covers", label: m.covercheck_section(), icon: "imagecheck", admin: true },
      { id: "cleanup", label: m.cl_section(), icon: "broom", admin: true },
      { id: "requests", label: m.requests_section(), icon: "inbox", admin: true },
      { id: "downloads", label: m.downloads_section(), icon: "download", admin: true },
      { id: "people", label: m.users_section(), icon: "people", admin: true },
    ].filter((s) => !s.admin || session.isAdmin) as { id: SettingsSection; label: string; icon: IconName }[],
  );
  // Members who open an admin section see their profile instead.
  const active = $derived(sections.some((s) => s.id === section) ? section : "profile");

  // On narrow screens the section list scrolls sideways: keep the active one visible.
  let sideNav = $state<HTMLElement>();
  $effect(() => {
    active;
    sideNav?.querySelector<HTMLElement>("a.active")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  });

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

  // Playback: loading new music for the mixes
  let fetchBusy = $state(false);
  let castGuide = $state(false);
  // "So richtest du Chromecast ein": needs HTTPS, so the steps are about that.
  const castSteps = $derived<Step[]>([
    { title: m.cast_g1_title(), text: m.cast_g1_text(), items: [m.cast_g1_a(), m.cast_g1_b()], hint: m.cast_g1_hint() },
    { title: m.cast_g2_title(), text: m.cast_g2_text() },
    { title: m.cast_g3_title(), text: m.cast_g3_text(), hint: m.cast_g3_hint() },
  ]);

  // The own Cast receiver ID (admins), so devices show "Fjolka".
  let castAppId = $state("");
  let castAppBusy = $state(false);
  let castAppGuide = $state(false);
  const castAppSteps = $derived<Step[]>([
    { title: m.cast_a1_title(), text: m.cast_a1_text(), link: { href: "https://cast.google.com/publish", label: m.cast_a1_link() }, hint: m.cast_a1_hint() },
    { title: m.cast_a2_title(), items: [m.cast_a2_a(), m.cast_a2_b(), m.cast_a2_c(), m.cast_a2_d()] },
    { title: m.cast_a3_title(), items: [m.cast_a3_a(), m.cast_a3_b(), m.cast_a3_c()], hint: m.cast_a3_hint() },
    { title: m.cast_a4_title(), text: m.cast_a4_text(), hint: m.cast_a4_hint() },
  ]);
  $effect(() => {
    if (active === "playback" && session.isAdmin) {
      api
        .castConfig()
        .then((c) => (castAppId = c.appId))
        .catch(() => toast.show(m.load_error()));
    }
  });
  async function saveCastApp(e: SubmitEvent) {
    e.preventDefault();
    castAppBusy = true;
    try {
      castAppId = (await api.setCastAppId(castAppId)).appId;
      cast.useReceiver(castAppId);
      toast.show(cast.connected ? m.cast_app_saved_later() : m.saved());
    } catch (err) {
      toast.show(err instanceof ApiError && err.status === 400 ? m.cast_app_invalid() : m.error_generic());
    }
    castAppBusy = false;
  }
  $effect(() => {
    if (active === "playback") requests.loadInfo();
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
  async function savePassword(e: SubmitEvent) {
    e.preventDefault();
    try {
      await api.changePassword(current, next);
      current = next = "";
      passwordMsg = `${m.password_changed()} ${m.app_passwords_revoked()}`;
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
    if (active === "apps") loadApps();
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

  // Library (admin)
  let scan = $state<ScanStatus | null>(null);
  let stats = $state<Stats | null>(null);
  let meta = $state<MetadataStatus | null>(null);
  let disc = $state<DiscoveryStatus | null>(null);
  $effect(() => {
    if (active !== "library") return;
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    let wasRunning = false;
    const poll = async () => {
      try {
        scan = await api.scanStatus();
        if (!stats || (wasRunning && !scan.running)) stats = await api.stats();
        wasRunning = scan.running;
      } catch {
        /* ignore */
      }
      try {
        meta = await api.metadataStatus();
      } catch {
        /* ignore */
      }
      try {
        disc = await api.discoveryStatus();
      } catch {
        /* ignore */
      }
      if (!stopped) timer = setTimeout(poll, scan?.running || meta?.running || meta?.artwork?.running || meta?.artwork?.shrink?.running || meta?.artistInfo?.running || disc?.running ? 1000 : 10000);
    };
    poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });
  async function startScan() {
    await api.startScan().catch(() => {});
    scan = await api.scanStatus();
  }

  async function startMatching(retryUnmatched: boolean) {
    await api.startMatching(retryUnmatched).catch(() => {});
    meta = await api.metadataStatus().catch(() => meta);
  }
  let artSettings = $state<ArtworkSettings | null>(null);
  $effect(() => {
    if (active === "library") api.artworkSettings().then((a) => (artSettings = a)).catch(() => {});
  });
  // The cover check's minimum resolution, to warn when the size limit is below it.
  let coverCheckMin = $state(0);
  $effect(() => {
    if (active === "library") api.coverCheckStatus().then((c) => (coverCheckMin = c.settings.minSize)).catch(() => {});
  });
  async function setMaxSize(value: string) {
    const v = Number(value);
    try {
      artSettings = await api.setArtworkMaxSize(v);
      toast.show(m.saved());
    } catch {
      toast.show(m.error_generic());
    }
  }
  async function shrinkCovers() {
    try {
      await api.shrinkArtwork();
      shrinkWasRunning = true;
    } catch {
      toast.show(m.cover_shrink_failed());
    }
    meta = await api.metadataStatus().catch(() => meta);
  }
  // Tell the admin when a shrink pass that was running has finished.
  let shrinkWasRunning = false;
  $effect(() => {
    const sh = meta?.artwork?.shrink;
    if (!sh) return;
    if (sh.running) shrinkWasRunning = true;
    else if (shrinkWasRunning) {
      shrinkWasRunning = false;
      toast.show(sh.error ? m.cover_shrink_failed() : sh.shrunk > 0 ? m.cover_shrink_done({ count: number(sh.albums, prefs.locale) }) : m.cover_shrink_none());
    }
  });
  const coverPrefs: CoverPreference[] = ["clean", "fill", "local"];
  const coverPrefText: Record<CoverPreference, () => [string, string]> = {
    clean: () => [m.cover_pref_clean(), m.cover_pref_clean_hint()],
    fill: () => [m.cover_pref_fill(), m.cover_pref_fill_hint()],
    local: () => [m.cover_pref_local(), m.cover_pref_local_hint()],
  };
  async function setCoverPreference(p: CoverPreference) {
    if (artSettings?.preference === p) return;
    artSettings = await api.setArtworkPreference(p).catch(() => artSettings);
    meta = await api.metadataStatus().catch(() => meta);
  }
  async function startArtwork() {
    await api.startArtwork().catch(() => {});
    meta = await api.metadataStatus().catch(() => meta);
  }
  async function startDiscovery() {
    await api.startDiscovery().catch(() => {});
    disc = await api.discoveryStatus().catch(() => disc);
  }
  let discSettings = $state<DiscoverySettings | null>(null);
  let lastfmKey = $state("");
  let keyMsg = $state("");
  $effect(() => {
    if (active === "library") api.discoverySettings().then((d) => (discSettings = d)).catch(() => {});
  });
  async function saveLastfmKey(e: SubmitEvent, remove = false) {
    e.preventDefault();
    if (!remove && !lastfmKey.trim()) return;
    try {
      discSettings = await api.setLastfmKey(remove ? "" : lastfmKey.trim());
      keyMsg = remove ? m.discovery_key_removed() : m.discovery_key_saved();
      lastfmKey = "";
      disc = await api.discoveryStatus().catch(() => disc);
    } catch {
      keyMsg = m.discovery_key_error();
    }
  }
  const albumPercent = $derived(meta && meta.albums.total > 0 ? Math.round((meta.albums.matched / meta.albums.total) * 100) : 0);

  // Requests (admin)
  let reqSettings = $state<RequestSettings | null>(null);
  let reqQuota = $state("0");
  let reqMsg = $state("");
  let reqOnline = $state(true);
  $effect(() => {
    if (active !== "requests") return;
    api.requestSettings().then((s) => {
      reqSettings = s;
      reqQuota = String(s.weeklyQuota);
    }).catch(() => {});
    api.requestsInfo().then((i) => (reqOnline = i.online)).catch(() => {});
  });
  async function setApproval(approval: "always" | "never") {
    if (reqSettings?.approval === approval) return;
    try {
      reqSettings = await api.setRequestSettings({ approval });
      reqMsg = m.saved();
    } catch {
      reqMsg = m.error_generic();
    }
  }
  async function saveQuota(e: SubmitEvent) {
    e.preventDefault();
    const n = Number(reqQuota);
    if (!Number.isInteger(n) || n < 0 || n > 1000) {
      reqMsg = m.error_generic();
      return;
    }
    try {
      reqSettings = await api.setRequestSettings({ weeklyQuota: n });
      reqQuota = String(reqSettings.weeklyQuota);
      reqMsg = m.saved();
    } catch {
      reqMsg = m.error_generic();
    }
  }

  // People (admin)
  let users = $state<User[]>([]);
  let usersMsg = $state("");
  const loadUsers = () => api.users().then((u) => (users = u));
  // Per-person request rules; the server settings are the defaults.
  let overrides = $state<Record<number, RequestOverride>>({});
  let defaults = $state<RequestSettings | null>(null);
  async function loadOverrides() {
    try {
      const [list, def] = await Promise.all([api.requestOverrides(), api.requestSettings()]);
      overrides = Object.fromEntries(list.map((o) => [o.id, { approval: o.approval, weeklyQuota: o.weeklyQuota }]));
      defaults = def;
    } catch {
      /* acquisition is off on this server: no controls */
    }
  }
  $effect(() => {
    if (active === "people") {
      loadUsers();
      loadOverrides();
    }
  });
  const ovr = (id: number): RequestOverride => overrides[id] ?? { approval: null, weeklyQuota: null };
  async function saveOverride(u: User, next: RequestOverride) {
    const before = overrides[u.id];
    overrides[u.id] = next;
    try {
      overrides[u.id] = await api.setRequestOverride(u.id, next);
      usersMsg = "";
    } catch {
      if (before) overrides[u.id] = before;
      else delete overrides[u.id];
      usersMsg = m.error_generic();
    }
  }
  function pickApproval(u: User, v: string) {
    saveOverride(u, { ...ovr(u.id), approval: v === "default" ? null : (v as "always" | "never") });
  }
  function pickQuota(u: User, v: string) {
    const n = v === "default" ? null : v === "unlimited" ? 0 : Math.max(defaults?.weeklyQuota ?? 0, 5);
    saveOverride(u, { ...ovr(u.id), weeklyQuota: n });
  }
  function typeQuota(u: User, e: Event) {
    const input = e.currentTarget as HTMLInputElement;
    const n = Number(input.value);
    if (!Number.isInteger(n) || n < 1 || n > 1000) {
      input.value = String(ovr(u.id).weeklyQuota ?? "");
      return;
    }
    if (n !== ovr(u.id).weeklyQuota) saveOverride(u, { ...ovr(u.id), weeklyQuota: n });
  }
  const quotaMode = (o: RequestOverride) => (o.weeklyQuota === null ? "default" : o.weeklyQuota === 0 ? "unlimited" : "number");
  const defaultApprovalText = (d: RequestSettings) => (d.approval === "always" ? m.user_req_yes() : m.user_req_no());
  const defaultQuotaText = (d: RequestSettings) => (d.weeklyQuota === 0 ? m.user_req_unlimited() : String(d.weeklyQuota));

  let adding = $state(false);
  let nu = $state({ username: "", displayName: "", password: "", role: "user" as Role });
  async function addUser(e: SubmitEvent) {
    e.preventDefault();
    try {
      await api.createUser(nu);
      nu = { username: "", displayName: "", password: "", role: "user" };
      usersMsg = "";
      adding = false;
      await loadUsers();
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }

  let menuFor = $state<number | null>(null);
  let confirmDelete = $state<number | null>(null);
  let resetFor = $state<number | null>(null);
  let resetPassword = $state("");

  async function setRole(u: User, role: Role) {
    menuFor = null;
    try {
      await api.updateUser(u.id, { role });
      usersMsg = "";
      await loadUsers();
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }
  async function remove(u: User) {
    try {
      await api.deleteUser(u.id);
      confirmDelete = null;
      usersMsg = "";
      await loadUsers();
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }
  async function doReset(e: SubmitEvent, u: User) {
    e.preventDefault();
    try {
      await api.updateUser(u.id, { password: resetPassword });
      resetFor = null;
      resetPassword = "";
      usersMsg = `${m.saved()} ${m.app_passwords_revoked()}`;
    } catch (err) {
      usersMsg = m[accountError(err)]();
    }
  }

  function closeMenu(e: FocusEvent) {
    const next = e.relatedTarget as Node | null;
    if (!next || !(e.currentTarget as HTMLElement).contains(next)) menuFor = null;
  }

  const initial = (u: { displayName: string; username: string }) => (u.displayName || u.username).charAt(0).toUpperCase();
</script>

<div class="page">
  <h1 class="page-title">{m.settings()}</h1>

  <div class="layout">
    <nav class="side" bind:this={sideNav} aria-label={m.settings()}>
      {#each sections as s (s.id)}
        <a href={`/settings/${s.id}`} class:active={active === s.id} aria-current={active === s.id ? "page" : undefined}>
          <Icon name={s.icon} />
          <span>{s.label}</span>
        </a>
      {/each}
    </nav>

    <div class="content">
      {#if active === "profile" && session.user}
        <section class="card">
          <div class="identity">
            <span class="avatar big" aria-hidden="true">{initial(session.user)}</span>
            <div>
              <h2>{session.user.displayName}</h2>
              <p class="muted">
                {session.user.username} · {session.user.role === "admin" ? m.role_admin() : m.role_user()}
              </p>
            </div>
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
              <button type="button" class="choice" aria-pressed={prefs.mode === "light"} onclick={() => prefs.setMode("light")}>
                <Icon name="sun" />{m.mode_light()}
              </button>
              <button type="button" class="choice" aria-pressed={prefs.mode === "dark"} onclick={() => prefs.setMode("dark")}>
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
          {#if session.isAdmin}
            <form onsubmit={saveCastApp}>
              <label>
                {m.cast_app_label()}
                <input type="text" bind:value={castAppId} placeholder={m.cast_app_placeholder()} autocomplete="off" autocapitalize="characters" spellcheck="false" />
                <small class="muted">{m.cast_app_hint()}</small>
              </label>
              <div class="row">
                <button type="submit" class="btn btn-primary" disabled={castAppBusy}>{m.save()}</button>
                <button type="button" class="btn btn-secondary" onclick={() => (castAppGuide = true)}>{m.cast_app_guide_open()}</button>
              </div>
            </form>
          {/if}
        </section>
        {#if session.user}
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
      {:else if active === "spotify"}
        <SpotifySettings />
      {:else if active === "apps" && session.user}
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
      {:else if active === "library"}
        <section class="card">
          <h2>{m.library_section()}</h2>
          {#if stats}
            <div class="stats">
              <div><strong class="num">{number(stats.artists, prefs.locale)}</strong><span class="muted">{m.library_artists()}</span></div>
              <div><strong class="num">{number(stats.albums, prefs.locale)}</strong><span class="muted">{m.library_albums()}</span></div>
              <div><strong class="num">{number(stats.tracks, prefs.locale)}</strong><span class="muted">{m.search_tracks()}</span></div>
            </div>
          {/if}
          <p class="muted">
            {#if scan?.finishedAt}
              {m.scan_last({
                date: dateFmt.format(new Date(scan.finishedAt)),
                added: String(scan.added),
                updated: String(scan.updated),
                removed: String(scan.removed),
              })}
            {:else if !scan?.running}
              {m.scan_never()}
            {/if}
          </p>
          {#if scan?.error}<p class="note">{scan.error}</p>{/if}
          <p class="muted">{m.scan_hint()}</p>
          <div class="row">
            <button type="button" class="btn btn-primary" disabled={scan?.running} onclick={startScan}>
              {scan?.running ? m.scan_running({ seen: String(scan.seen) }) : m.scan_now()}
            </button>
          </div>
        </section>
        <section class="card">
          <h2>{m.metadata_section()}</h2>
          {#if meta}
            <div class="progress" role="progressbar" aria-label={m.metadata_progress()} aria-valuemin={0} aria-valuemax={100} aria-valuenow={albumPercent}>
              <span style:width={`${albumPercent}%`}></span>
            </div>
            <p class="num">
              <strong>{m.metadata_albums_matched({ matched: number(meta.albums.matched, prefs.locale), total: number(meta.albums.total, prefs.locale) })}</strong>
              <span class="muted"> · {m.metadata_artists_matched({ matched: number(meta.artists.matched, prefs.locale), total: number(meta.artists.total, prefs.locale) })}</span>
            </p>
            {#if meta.artistInfo && meta.artistInfo.artists.eligible > 0}
              {@const info = meta.artistInfo}
              <p class="muted num" role={info.running ? "status" : undefined}>
                {#if info.running}
                  {m.artistinfo_running({ done: number(info.processed, prefs.locale), total: number(info.queued, prefs.locale) })}
                {:else}
                  {m.artistinfo_stats({ bios: number(info.artists.withBio, prefs.locale), total: number(info.artists.eligible, prefs.locale), images: number(info.artists.withImage, prefs.locale) })}
                {/if}
              </p>
              {#if info.error}<p class="note">{info.error}</p>{/if}
            {/if}
            {#if meta.albums.unmatched + meta.artists.unmatched > 0}
              <p class="muted num">{m.metadata_unmatched({ count: number(meta.albums.unmatched + meta.artists.unmatched, prefs.locale) })}</p>
            {/if}
            {#if meta.running}
              <p class="muted num" role="status">
                {m.metadata_running({ done: number(meta.processed, prefs.locale), total: number(meta.queued, prefs.locale) })}
                {#if meta.current}<br />{m.metadata_current({ name: meta.current })}{/if}
              </p>
            {:else if meta.finishedAt}
              <p class="muted">{m.metadata_last({ date: dateFmt.format(new Date(meta.finishedAt)) })}</p>
            {/if}
            {#if meta.error}<p class="note">{meta.error}</p>{/if}
            <p class="muted">{m.metadata_hint()}</p>
            {#if !meta.online}<p class="note">{m.metadata_offline()}</p>{/if}
            <div class="row">
              <button type="button" class="btn btn-primary" disabled={meta.running || !meta.online} onclick={() => startMatching(false)}>
                {m.metadata_run()}
              </button>
              {#if meta.albums.unmatched + meta.artists.unmatched > 0}
                <button type="button" class="btn btn-quiet" disabled={meta.running || !meta.online} onclick={() => startMatching(true)}>
                  {m.metadata_retry()}
                </button>
              {/if}
            </div>
          {/if}
        </section>
        <section class="card">
          <h2>{m.cover_section()}</h2>
          {#if artSettings}
            <fieldset>
              <legend>{m.cover_pref_label()}</legend>
              <div class="choices">
                {#each coverPrefs as p (p)}
                  <button type="button" class="choice" aria-pressed={artSettings.preference === p} onclick={() => setCoverPreference(p)}>
                    {coverPrefText[p]()[0]}
                  </button>
                {/each}
              </div>
              <small class="muted">{coverPrefText[artSettings.preference]()[1]}</small>
            </fieldset>
            <label class="maxsize">
              <span>{m.cover_max_size_label()}</span>
              <Select
                value={String(artSettings.maxSize)}
                onchange={setMaxSize}
                label={m.cover_max_size_label()}
                options={COVER_MAX_SIZES.map((px) => ({
                  value: String(px),
                  label: px === 0 ? m.cover_max_size_original() : m.cover_max_size_px({ px: number(px, prefs.locale) }),
                }))}
              />
              <small class="muted">{m.cover_max_size_hint()}</small>
            </label>
            {#if artSettings.maxSize > 0 && coverCheckMin > artSettings.maxSize}
              <p class="muted">{m.cover_max_size_warn({ min: number(coverCheckMin, prefs.locale) })}</p>
            {/if}
            {#if meta?.artwork?.shrink?.running}
              <p class="muted num" role="status">{m.cover_shrink_running({ done: number(meta.artwork.shrink.processed, prefs.locale), total: number(meta.artwork.shrink.total, prefs.locale) })}</p>
            {/if}
            <div class="row">
              <button type="button" class="btn btn-quiet shrinkbtn" disabled={artSettings.maxSize === 0 || meta?.artwork?.shrink?.running} onclick={shrinkCovers}>
                {m.cover_shrink_run()}
              </button>
            </div>
            <p class="muted">{artSettings.fanart ? m.cover_fanart_on() : m.cover_fanart_off()}</p>
            {#if meta?.artwork}
              {@const art = meta.artwork}
              {#if art.albums.eligible > 0}
                <p class="num">
                  <strong>{m.cover_stats({ online: number(art.albums.online, prefs.locale), total: number(art.albums.eligible, prefs.locale), clean: number(art.albums.clean, prefs.locale) })}</strong>
                </p>
              {/if}
              {#if art.running}
                <p class="muted num" role="status">
                  {m.cover_running({ done: number(art.processed, prefs.locale), total: number(art.queued, prefs.locale) })}
                  {#if art.current}<br />{m.metadata_current({ name: art.current })}{/if}
                </p>
              {:else}
                {#if art.albums.pending > 0}<p class="muted num">{m.cover_pending({ count: number(art.albums.pending, prefs.locale) })}</p>{/if}
                {#if art.finishedAt}<p class="muted">{m.cover_last({ date: dateFmt.format(new Date(art.finishedAt)) })}</p>{/if}
              {/if}
              {#if art.error}<p class="note">{art.error}</p>{/if}
            {/if}
            <p class="muted">{m.cover_hint()}</p>
            {#if !artSettings.online}<p class="note">{m.metadata_offline()}</p>{/if}
            <div class="row">
              <button type="button" class="btn btn-primary" disabled={!artSettings.online || meta?.artwork?.running || artSettings.preference === "local"} onclick={startArtwork}>
                {m.cover_run()}
              </button>
            </div>
          {/if}
        </section>
        <section class="card">
          <h2>{m.discovery_section()}</h2>
          {#if disc}
            {@const c = disc.counts}
            <div class="progress" role="progressbar" aria-label={m.discovery_section()} aria-valuemin={0} aria-valuemax={100} aria-valuenow={c.artistsTotal > 0 ? Math.round((c.artistsChecked / c.artistsTotal) * 100) : 0}>
              <span style:width={`${c.artistsTotal > 0 ? Math.round((c.artistsChecked / c.artistsTotal) * 100) : 0}%`}></span>
            </div>
            <p class="num">
              <strong>{m.discovery_stats({ checked: number(c.artistsChecked, prefs.locale), total: number(c.artistsTotal, prefs.locale) })}</strong>
              <span class="muted"> · {discSettings?.lastfm ?? disc.lastfm ? m.discovery_lastfm_on() : m.discovery_lastfm_off()}</span>
            </p>
            <p class="muted num">{m.discovery_edges({ artists: number(c.artistEdges, prefs.locale), tracks: number(c.trackEdges, prefs.locale), popular: number(c.popularTracks, prefs.locale) })}</p>
            {#if disc.running}
              <p class="muted num" role="status">
                {m.discovery_running({ done: number(disc.processed, prefs.locale), total: number(disc.queued, prefs.locale) })}
                {#if disc.current}<br />{m.metadata_current({ name: disc.current })}{/if}
              </p>
            {:else if disc.finishedAt}
              <p class="muted">{m.discovery_last({ date: dateFmt.format(new Date(disc.finishedAt)) })}</p>
            {/if}
            {#if disc.error}<p class="note">{disc.error}</p>{/if}
            <p class="muted">{m.discovery_hint()}</p>
            {#if !disc.online}<p class="note">{m.discovery_offline()}</p>{/if}
            <div class="row">
              <button type="button" class="btn btn-primary" disabled={disc.running} onclick={startDiscovery}>{m.discovery_run()}</button>
            </div>
            <form onsubmit={saveLastfmKey}>
              <label>
                <span>{m.discovery_lastfm_label()}</span>
                <input
                  bind:value={lastfmKey}
                  type="password"
                  autocomplete="off"
                  autocapitalize="none"
                  spellcheck="false"
                  maxlength="128"
                  placeholder={discSettings?.lastfm ? m.discovery_lastfm_placeholder_set() : m.discovery_lastfm_placeholder()}
                />
                <small class="muted">{m.discovery_lastfm_hint()}</small>
              </label>
              <div class="row">
                <button type="submit" class="btn btn-secondary" disabled={!lastfmKey.trim()}>{m.save()}</button>
                {#if discSettings?.lastfm}
                  <button type="button" class="btn btn-quiet" onclick={(e) => saveLastfmKey(e as unknown as SubmitEvent, true)}>{m.discovery_key_remove()}</button>
                {/if}
                {#if keyMsg}<span class="muted" role="status">{keyMsg}</span>{/if}
              </div>
            </form>
          {/if}
        </section>
        <RetouchCard />
      {:else if active === "covers"}
        <CoverCheckSection />
      {:else if active === "cleanup"}
        <CleanupSection />
      {:else if active === "requests"}
        <section class="card">
          <h2>{m.req_set_title()}</h2>
          {#if reqSettings}
            <fieldset>
              <legend>{m.req_set_approval()}</legend>
              <div class="options">
                {#each [["always", m.req_set_always(), m.req_set_always_hint()], ["never", m.req_set_never(), m.req_set_never_hint()]] as [value, label, hint] (value)}
                  <label class="option" class:on={reqSettings.approval === value}>
                    <input type="radio" name="approval" {value} checked={reqSettings.approval === value} onchange={() => setApproval(value as "always" | "never")} />
                    <span><strong>{label}</strong><small class="muted">{hint}</small></span>
                  </label>
                {/each}
              </div>
            </fieldset>
            <form onsubmit={saveQuota}>
              <label>
                <span>{m.req_set_quota()}</span>
                <input bind:value={reqQuota} type="number" inputmode="numeric" min="0" max="1000" step="1" />
                <small class="muted">{m.req_set_quota_hint()}</small>
              </label>
              <div class="row">
                <button type="submit" class="btn btn-secondary" disabled={reqQuota === String(reqSettings.weeklyQuota)}>{m.save()}</button>
                {#if reqMsg}<span class="muted" role="status">{reqMsg}</span>{/if}
              </div>
            </form>
            {#if !reqOnline}<p class="note">{m.req_set_offline()}</p>{/if}
          {/if}
        </section>
      {:else if active === "downloads"}
        <DownloadsSettings />
      {:else if active === "people"}
        <section class="card">
          <div class="head">
            <div>
              <h2>{m.users_section()}</h2>
              <p class="muted">{m.users_hint()}</p>
            </div>
            {#if !adding}
              <button type="button" class="btn btn-primary" onclick={() => (adding = true)}><Icon name="plus" />{m.add_user()}</button>
            {/if}
          </div>
          {#if usersMsg}<p class="note" role="status">{usersMsg}</p>{/if}

          {#if adding}
            <form class="add" onsubmit={addUser}>
              <div class="fields">
                <label><span>{m.username()}</span><input bind:value={nu.username} autocapitalize="none" spellcheck="false" required maxlength="64" autocomplete="off" /></label>
                <label><span>{m.display_name()}</span><input bind:value={nu.displayName} maxlength="64" autocomplete="off" /></label>
                <label><span>{m.password()}</span><input type="password" bind:value={nu.password} minlength="8" required autocomplete="new-password" /></label>
                <label>
                  <span>{m.role()}</span>
                  <Select
                    bind:value={nu.role}
                    label={m.role()}
                    options={[
                      { value: "user", label: m.role_user() },
                      { value: "admin", label: m.role_admin() },
                    ]}
                  />
                </label>
              </div>
              <div class="row">
                <button type="submit" class="btn btn-primary">{m.add_user()}</button>
                <button type="button" class="btn btn-quiet" onclick={() => (adding = false)}>{m.cancel()}</button>
              </div>
            </form>
          {/if}

          <ul class="users">
            {#each users as u (u.id)}
              <li>
                <span class="avatar" aria-hidden="true">{initial(u)}</span>
                <span class="who">
                  <strong>
                    {u.displayName}{u.id === session.user?.id ? ` (${m.you()})` : ""}
                    {#if u.role === "admin"}<span class="badge">{m.admin_badge()}</span>{/if}
                  </strong>
                  <span class="muted small">
                    {u.username} · {u.lastLoginAt ? m.last_login({ date: dateFmt.format(new Date(u.lastLoginAt)) }) : m.never_logged_in()}
                  </span>
                </span>
                <!-- svelte-ignore a11y_no_static_element_interactions (focus tracking only) -->
                <div class="more" onfocusout={closeMenu} onkeydown={(e) => e.key === "Escape" && (menuFor = null)}>
                  <button
                    type="button"
                    class="icon-btn quiet"
                    aria-label={m.more_actions({ name: u.displayName })}
                    aria-haspopup="menu"
                    aria-expanded={menuFor === u.id}
                    onclick={() => (menuFor = menuFor === u.id ? null : u.id)}
                  >
                    <Icon name="dots" />
                  </button>
                  {#if menuFor === u.id}
                    <div class="menu card" role="menu">
                      {#if u.role === "admin"}
                        <button role="menuitem" type="button" onclick={() => setRole(u, "user")}>{m.make_member()}</button>
                      {:else}
                        <button role="menuitem" type="button" onclick={() => setRole(u, "admin")}>{m.make_admin()}</button>
                      {/if}
                      {#if u.id !== session.user?.id}
                        <button role="menuitem" type="button" onclick={() => ((resetFor = u.id), (resetPassword = ""), (menuFor = null))}>{m.reset_password()}</button>
                        <button role="menuitem" type="button" onclick={() => ((confirmDelete = u.id), (menuFor = null))}>{m.delete_user()}</button>
                      {/if}
                    </div>
                  {/if}
                </div>
                {#if defaults}
                  <div class="rules">
                    {#if u.role === "admin"}
                      <p class="muted small">{m.user_req_admin()}</p>
                    {:else}
                      {@const o = ovr(u.id)}
                      <label>
                        <span class="small">{m.user_req_approval()}</span>
                        <Select
                          value={o.approval ?? "default"}
                          onchange={(v) => pickApproval(u, v)}
                          label={m.user_req_approval()}
                          options={[
                            { value: "default", label: m.user_req_default({ value: defaultApprovalText(defaults) }) },
                            { value: "always", label: m.user_req_yes() },
                            { value: "never", label: m.user_req_no() },
                          ]}
                        />
                      </label>
                      <label>
                        <span class="small">{m.user_req_quota()}</span>
                        <span class="pair">
                          <Select
                            value={quotaMode(o)}
                            onchange={(v) => pickQuota(u, v)}
                            label={m.user_req_quota()}
                            options={[
                              { value: "default", label: m.user_req_default({ value: defaultQuotaText(defaults) }) },
                              { value: "unlimited", label: m.user_req_unlimited() },
                              { value: "number", label: m.user_req_number() },
                            ]}
                          />
                          {#if o.weeklyQuota !== null && o.weeklyQuota > 0}
                            <input type="number" inputmode="numeric" min="1" max="1000" step="1" value={o.weeklyQuota} aria-label={m.user_req_quota()} onchange={(e) => typeQuota(u, e)} />
                            <span class="muted small">{m.user_req_per_week()}</span>
                          {/if}
                        </span>
                      </label>
                    {/if}
                  </div>
                {/if}
                {#if confirmDelete === u.id}
                  <div class="inline">
                    <p class="small">{m.delete_user_confirm({ name: u.displayName })}</p>
                    <div class="row">
                      <button type="button" class="btn btn-primary" onclick={() => remove(u)}>{m.delete_user()}</button>
                      <button type="button" class="btn btn-quiet" onclick={() => (confirmDelete = null)}>{m.cancel()}</button>
                    </div>
                  </div>
                {/if}
                {#if resetFor === u.id}
                  <form class="inline" onsubmit={(e) => doReset(e, u)}>
                    <label>
                      <span>{m.new_password_for({ name: u.displayName })}</span>
                      <input type="password" bind:value={resetPassword} autocomplete="new-password" minlength="8" required />
                    </label>
                    <div class="row">
                      <button type="submit" class="btn btn-primary">{m.save()}</button>
                      <button type="button" class="btn btn-quiet" onclick={() => (resetFor = null)}>{m.cancel()}</button>
                    </div>
                  </form>
                {/if}
              </li>
            {/each}
          </ul>
        </section>
      {/if}
    </div>
  </div>
</div>

{#if castGuide}
  <GuideWizard title={m.cast_guide_title()} steps={castSteps} onclose={() => (castGuide = false)} />
{/if}
{#if castAppGuide}
  <GuideWizard title={m.cast_app_guide_title()} steps={castAppSteps} onclose={() => (castAppGuide = false)} />
{/if}

<style>
  .layout {
    margin-top: 28px;
    display: grid;
    grid-template-columns: 220px minmax(0, 720px);
    gap: 32px;
    align-items: start;
  }
  .content {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .side {
    display: flex;
    flex-direction: column;
    gap: 2px;
    position: sticky;
    top: calc(var(--fj-header-h) + 28px);
  }
  .side a {
    display: flex;
    align-items: center;
    gap: 12px;
    height: 44px;
    padding: 0 14px;
    border-radius: 22px;
    color: var(--fj-muted);
    font-size: 15px;
  }
  .side a:hover {
    color: var(--fj-text);
  }
  .side a.active {
    background: var(--fj-tint);
    color: var(--fj-text);
    font-weight: 600;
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
  small,
  .small {
    font-weight: 400;
    font-size: 13px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .note {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .identity {
    display: flex;
    align-items: center;
    gap: 18px;
  }
  .avatar {
    width: 44px;
    height: 44px;
    border-radius: 22px;
    background: var(--fj-alt-tint);
    display: flex;
    align-items: center;
    justify-content: center;
    font-weight: 700;
    flex-shrink: 0;
  }
  .avatar.big {
    width: 64px;
    height: 64px;
    border-radius: 32px;
    font-size: 24px;
  }
  fieldset {
    border: 0;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  legend {
    font-weight: 600;
    font-size: 14px;
    padding: 0;
    margin-bottom: 10px;
  }
  .maxsize {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
    align-items: flex-start;
  }
  .btn.shrinkbtn {
    background: var(--fj-bg);
  }
  .maxsize :global(.fj-select) {
    width: 160px;
  }
  .choices {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .choice {
    height: 44px;
    padding: 0 18px;
    border-radius: 22px;
    border: 0;
    background: var(--fj-bg);
    box-shadow: 0 0 0 1px var(--fj-line);
    display: inline-flex;
    align-items: center;
    gap: 10px;
    font-size: 15px;
  }
  .choice[aria-pressed="true"] {
    box-shadow: 0 0 0 2px var(--fj-text);
    font-weight: 600;
  }
  .options {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .option {
    flex-direction: row;
    align-items: flex-start;
    gap: 14px;
    padding: 14px 16px;
    border-radius: 16px;
    background: var(--fj-bg);
    box-shadow: 0 0 0 1px var(--fj-line);
    cursor: pointer;
  }
  .option.on {
    box-shadow: 0 0 0 2px var(--fj-text);
  }
  .option:has(input:disabled) {
    opacity: 0.5;
    cursor: default;
  }
  .option input {
    flex-shrink: 0;
    margin: 3px 0 0;
    accent-color: var(--fj-text);
    width: 18px;
    height: 18px;
  }
  .option span {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .swatch {
    width: 18px;
    height: 18px;
    border-radius: 9px;
  }
  .progress {
    height: 8px;
    border-radius: 4px;
    background: var(--fj-track);
    overflow: hidden;
  }
  .progress span {
    display: block;
    height: 100%;
    border-radius: 4px;
    background: var(--fj-block);
    transition: width 0.4s ease;
  }
  .stats {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 12px;
  }
  .stats div {
    background: var(--fj-bg);
    border-radius: 18px;
    padding: 16px 18px;
    display: flex;
    flex-direction: column;
  }
  .stats strong {
    font-size: 28px;
    letter-spacing: -0.02em;
  }
  .head {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 16px;
  }
  .head p {
    margin-top: 4px;
  }
  .add {
    background: var(--fj-bg);
    border-radius: 18px;
    padding: 20px;
  }
  .fields {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px;
  }
  .add input,
  .add :global(.fj-select-trigger) {
    background: var(--fj-surface);
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
  }
  .users {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .users li {
    display: grid;
    grid-template-columns: 44px minmax(0, 1fr) auto;
    align-items: center;
    gap: 14px;
    padding: 12px 0;
    border-top: 1px solid var(--fj-line);
  }
  .who {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .who strong {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .badge {
    background: var(--fj-block);
    color: var(--fj-on-block);
    font-size: 12px;
    font-weight: 700;
    padding: 2px 10px;
    border-radius: 10px;
  }
  .more {
    position: relative;
  }
  .quiet {
    box-shadow: none;
    background: transparent;
  }
  .quiet:hover {
    background: var(--fj-bg);
  }
  .menu {
    position: absolute;
    right: 0;
    top: 48px;
    min-width: 210px;
    padding: 6px;
    display: flex;
    flex-direction: column;
    z-index: 10;
  }
  .menu button {
    height: 44px;
    padding: 0 12px;
    border: 0;
    border-radius: 12px;
    background: transparent;
    text-align: left;
    font-size: 15px;
  }
  .menu button:hover,
  .menu button:focus-visible {
    background: var(--fj-tint);
  }
  .rules {
    grid-column: 2 / -1;
    display: flex;
    flex-wrap: wrap;
    gap: 10px 16px;
  }
  .rules label {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
    flex: 1 1 200px;
  }
  .rules :global(.fj-select-trigger),
  .rules input {
    height: 44px;
    min-width: 0;
  }
  .rules .pair {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .rules .pair :global(.fj-select) {
    flex: 1 1 0;
  }
  .rules .pair input {
    flex: 0 0 84px;
    width: 84px;
  }
  .inline {
    grid-column: 2 / -1;
    display: flex;
    flex-direction: column;
    gap: 10px;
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

  @media (max-width: 900px) {
    .layout {
      grid-template-columns: 1fr;
      gap: 16px;
    }
    .side {
      position: static;
      flex-direction: row;
      overflow-x: auto;
      scrollbar-width: none;
    }
    .side a {
      flex-shrink: 0;
    }
  }
  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
    .fields {
      grid-template-columns: 1fr;
    }
    .copyfield {
      grid-template-columns: minmax(0, 1fr) auto;
      padding: 10px 6px 10px 16px;
    }
    .copyfield .label {
      grid-column: 1 / -1;
    }
    .head {
      flex-direction: column;
    }
  }
</style>
