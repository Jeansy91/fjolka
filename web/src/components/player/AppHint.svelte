<script lang="ts">
  // In an Android browser: that there is an app. Closed once, it stays away;
  // the card in Settings, Apps remains.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { ANDROID_APK_URL, api } from "../../lib/api";
  import { dismissHint, wantsHint } from "../../lib/appHint";
  import { findNativeApp } from "../../lib/player/nativeBridge";
  import LogoMark from "../shell/LogoMark.svelte";
  import Icon from "../ui/Icon.svelte";
  import AppInstallGuide from "./AppInstallGuide.svelte";

  /** `hidden` where the page itself offers the app. */
  let { hidden = false }: { hidden?: boolean } = $props();

  let wanted = $state(false);
  let guide = $state(false);

  onMount(() => {
    wantsHint(navigator, !!findNativeApp(), () => api.androidApp()).then((w) => (wanted = w));
  });

  function close() {
    dismissHint();
    wanted = guide = false;
  }
</script>

{#if wanted && !hidden}
  <aside aria-label={m.andapp_hint_title()}>
    <span class="mark"><LogoMark size={36} /></span>
    <div class="text">
      <strong>{m.andapp_hint_title()}</strong>
      <span class="muted">{m.andapp_hint_text()}</span>
    </div>
    <!-- The download starts with the click; the guide says what comes next. -->
    <a class="btn btn-primary" href={ANDROID_APK_URL} download onclick={() => (guide = true)}>
      <Icon name="download" size={16} />{m.andapp_download()}
    </a>
    <button type="button" class="icon-btn on-tint" aria-label={m.andapp_hint_close()} title={m.andapp_hint_close()} onclick={close}>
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
  .text .muted {
    font-size: 14px;
    /* Readable on the tint, in both modes. */
    color: var(--fj-text);
  }
  a {
    grid-area: download;
  }
  button {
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
    a {
      justify-self: start;
    }
  }
</style>
