<script lang="ts">
  // In an Android browser: that there is an app. In the app: that there is a
  // newer one, to install with a tap. Closed, a hint stays away (in the app
  // until the next version); the card in Settings, Apps remains.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { ANDROID_APK_URL, api } from "../../lib/api";
  import { dismissHint, wantsHint } from "../../lib/appHint";
  import { dismissUpdateHint, tapUpdateView, updateToHint } from "../../lib/appUpdate";
  import { player } from "../../lib/player.svelte";
  import { findNativeApp } from "../../lib/player/nativeBridge";
  import LogoMark from "../shell/LogoMark.svelte";
  import Icon from "../ui/Icon.svelte";
  import AppInstallGuide from "./AppInstallGuide.svelte";
  import AppProgress from "./AppProgress.svelte";

  /** `hidden` where the page itself offers the app. */
  let { hidden = false }: { hidden?: boolean } = $props();

  let wanted = $state(false);
  let guide = $state(false);
  let closed = $state<string | null>(null);

  const found = $derived(updateToHint(player.appInfo));
  const update = $derived(found === closed ? null : found);
  const view = $derived(update && player.appInfo ? tapUpdateView(player.appInfo) : null);
  const updateText = $derived.by(() => {
    if (view?.state === "downloading") return m.andapp_downloading_any();
    if (view?.state === "checking") return m.andapp_checking();
    if (view?.state === "failed") return m.andapp_failed();
    return player.appInfo?.allowed ? m.andapp_install_note() : m.andapp_install_allow();
  });

  onMount(() => {
    wantsHint(navigator, !!findNativeApp(), () => api.androidApp()).then((w) => (wanted = w));
  });

  function close() {
    dismissHint();
    wanted = guide = false;
  }

  function closeUpdate(version: string) {
    dismissUpdateHint(version);
    closed = version;
  }
</script>

{#if update && view && !hidden}
  <aside aria-label={m.andapp_available({ version: update })}>
    <span class="mark"><LogoMark size={36} /></span>
    <div class="text">
      <strong>{m.andapp_available({ version: update })}</strong>
      <span class="muted" role="status">{updateText}</span>
      {#if player.appInfo?.progress}
        <AppProgress progress={player.appInfo.progress} label={updateText} />
      {/if}
    </div>
    <button type="button" class="btn btn-primary get" disabled={view.busy} onclick={() => player.appUpdate("install")}>
      {m.andapp_install()}
    </button>
    <button type="button" class="icon-btn on-tint close" aria-label={m.andapp_hint_close()} title={m.andapp_hint_close()} onclick={() => closeUpdate(update)}>
      <Icon name="close" size={18} />
    </button>
  </aside>
{:else if wanted && !hidden}
  <aside aria-label={m.andapp_hint_title()}>
    <span class="mark"><LogoMark size={36} /></span>
    <div class="text">
      <strong>{m.andapp_hint_title()}</strong>
      <span class="muted">{m.andapp_hint_text()}</span>
    </div>
    <!-- The download starts with the click; the guide says what comes next. -->
    <a class="btn btn-primary get" href={ANDROID_APK_URL} download onclick={() => (guide = true)}>
      <Icon name="download" size={16} />{m.andapp_download()}
    </a>
    <button type="button" class="icon-btn on-tint close" aria-label={m.andapp_hint_close()} title={m.andapp_hint_close()} onclick={close}>
      <Icon name="close" size={18} />
    </button>
  </aside>
{/if}

{#if guide}
  <AppInstallGuide started onclose={close} />
{/if}

<style>
  aside {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto auto;
    grid-template-areas: "mark text download close";
    align-items: center;
    gap: 8px 12px;
    margin: 16px var(--fj-gutter) 0;
    padding: 12px 12px 12px 16px;
    border-radius: 18px;
    background: var(--fj-tint);
  }
  .mark {
    grid-area: mark;
  }
  .text {
    grid-area: text;
    display: flex;
    flex-direction: column;
    line-height: 1.35;
  }
  .text :global(.loading) {
    margin-top: 8px;
  }
  .text > .muted {
    font-size: 14px;
    /* Readable on the tint, in both modes. */
    color: var(--fj-text);
  }
  .get {
    grid-area: download;
  }
  .close {
    grid-area: close;
  }
  @media (max-width: 640px) {
    aside {
      grid-template-columns: auto minmax(0, 1fr) auto;
      grid-template-areas:
        "mark text close"
        ". download .";
      align-items: start;
    }
    .get {
      justify-self: start;
    }
  }
</style>
