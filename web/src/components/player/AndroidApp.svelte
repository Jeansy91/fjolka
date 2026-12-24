<script lang="ts">
  // The Android app (docs/android.md, "Updates"): in a browser where to get it,
  // in the app which version it is and how it stays up to date.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { ANDROID_APK_URL, api, type AndroidRelease } from "../../lib/api";
  import { updateView } from "../../lib/appUpdate";
  import { fileSize } from "../../lib/format";
  import { player } from "../../lib/player.svelte";
  import { findNativeApp } from "../../lib/player/nativeBridge";
  import { prefs } from "../../lib/prefs.svelte";
  import GuideWizard, { type Step } from "../ui/GuideWizard.svelte";
  import Icon from "../ui/Icon.svelte";
  import Switch from "../ui/Switch.svelte";

  const inApp = !!findNativeApp();
  // What a browser can download; null where the server has no app.
  let release = $state<AndroidRelease | null>(null);
  let guide = $state(false);

  onMount(() => {
    if (!inApp) api.androidApp().then((r) => (release = r), () => {});
  });

  const view = $derived(player.appInfo && updateView(player.appInfo));
  const stateText = $derived.by(() => {
    if (!view) return "";
    const version = player.appInfo?.newVersion;
    if (view.state === "current") return m.andapp_current();
    if (view.state === "checking") return m.andapp_checking();
    if (view.state === "failed") return m.andapp_failed();
    if (view.state === "downloading") return version ? m.andapp_downloading({ version }) : m.andapp_downloading_any();
    if (view.state === "waiting") return version ? m.andapp_ready_auto({ version }) : m.andapp_ready_auto_any();
    return version ? m.andapp_ready({ version }) : m.andapp_ready_any();
  });

  const steps = $derived<Step[]>([
    { title: m.andapp_g1_title(), text: m.andapp_g1_text() },
    { title: m.andapp_g2_title(), text: m.andapp_g2_text() },
    { title: m.andapp_g3_title(), items: [m.andapp_g3_a({ address: location.origin }), m.andapp_g3_b(), m.andapp_g3_c()] },
  ]);
</script>

{#if inApp && player.appInfo}
  <section class="card">
    <h2><Icon name="phone" size={20} /> {m.andapp_title()}</h2>
    <p class="muted">{m.andapp_version({ version: player.appInfo.version })}</p>
    {#if !view}
      <p class="muted">{m.andapp_off()}</p>
    {:else}
      <div class="toggle">
        <div class="text">
          <strong id="andapp-auto">{m.andapp_auto()}</strong>
          <small class="muted">{m.andapp_auto_hint()}</small>
        </div>
        <Switch checked={player.appInfo.autoUpdate} labelledby="andapp-auto" onchange={(on) => player.setAutoUpdate(on)} />
      </div>
      {#if !player.appInfo.allowed}
        <div class="allow">
          <p>{m.andapp_not_allowed()}</p>
          <button type="button" class="btn btn-primary" onclick={() => player.appUpdate("allow")}>{m.andapp_allow()}</button>
        </div>
      {/if}
      <p role="status">{stateText}</p>
      <div class="row">
        {#if view.button === "install"}
          <button type="button" class="btn btn-primary" onclick={() => player.appUpdate("install")}>{m.andapp_install()}</button>
          <small class="muted">{m.andapp_install_hint()}</small>
        {:else}
          <button type="button" class="btn btn-secondary" disabled={view.busy} onclick={() => player.appUpdate("check")}>{m.andapp_check()}</button>
        {/if}
      </div>
    {/if}
  </section>
{:else if !inApp && release}
  <section class="card">
    <h2><Icon name="phone" size={20} /> {m.andapp_title()}</h2>
    <p>{m.andapp_pitch()}</p>
    <p class="muted num">{m.andapp_release({ version: release.versionName, size: fileSize(release.size, prefs.locale) })}</p>
    <div class="row">
      <a class="btn btn-primary" href={ANDROID_APK_URL} download><Icon name="download" size={16} />{m.andapp_download()}</a>
      <button type="button" class="btn btn-secondary" onclick={() => (guide = true)}>{m.andapp_guide_open()}</button>
    </div>
  </section>
{/if}

{#if guide}
  <GuideWizard title={m.andapp_guide_title()} {steps} onclose={() => (guide = false)} />
{/if}

<style>
  p {
    margin: 0;
    line-height: 1.45;
  }
  .toggle {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .allow {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 12px;
    padding: 14px 16px;
    border-radius: 18px;
    background: var(--fj-tint);
  }
</style>
