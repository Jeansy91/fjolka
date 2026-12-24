<script lang="ts">
  // Keeps a collection on the phone. Only there in an app that offers
  // downloads; offline only for what is there already.
  import { m } from "../../lib/paraglide/messages.js";
  import { downloads, downloadState } from "../../lib/downloads.svelte";
  import type { DownloadKind } from "../../lib/player/nativeBridge";
  import Icon from "../ui/Icon.svelte";
  import Modal from "../ui/Modal.svelte";

  let {
    kind,
    id,
    name,
    tint = false,
    disabled = false,
  }: {
    kind: DownloadKind;
    id: number;
    name: string;
    /** It sits on a tinted page head. */
    tint?: boolean;
    disabled?: boolean;
  } = $props();

  const item = $derived(downloads.item(kind, id));
  const phase = $derived(item ? downloadState(item, downloads.status) : null);
  const progress = $derived(item?.songs ? Math.min(1, item.done / item.songs) : 0);
  const label = $derived(
    !item
      ? m.off_add()
      : phase === "done"
        ? m.off_done_button()
        : phase === "failed"
          ? m.off_failed_button()
          : m.off_loading_button({ done: String(item.done), songs: String(item.songs) }),
  );
  let asking = $state(false);

  function tap() {
    if (item) asking = true;
    else downloads.set(kind, id, true);
  }

  function remove() {
    asking = false;
    downloads.set(kind, id, false);
  }
</script>

{#if downloads.available && (item || !downloads.offline)}
  <button
    type="button"
    class={["icon-btn", "download", tint && "on-tint", phase]}
    aria-label={label}
    title={label}
    aria-pressed={!!item}
    disabled={disabled && !item}
    onclick={tap}
  >
    {#if phase === "loading"}
      <svg class="ring" viewBox="0 0 44 44" aria-hidden="true">
        <circle class="rest" cx="22" cy="22" r="19" />
        <circle cx="22" cy="22" r="19" pathLength="100" stroke-dasharray="{Math.max(progress * 100, 4)} 100" />
      </svg>
      <Icon name="download" size={18} />
    {:else if phase === "done"}
      <Icon name="check" size={22} />
    {:else if phase === "failed"}
      <Icon name="download" />
      <span class="mark" aria-hidden="true">!</span>
    {:else}
      <Icon name="download" />
    {/if}
  </button>
{/if}

{#if asking}
  <Modal title={m.off_remove_title()} width={440} onclose={() => (asking = false)}>
    <p class="muted body">{m.off_remove_body({ name })}</p>
    {#snippet footer()}
      <button type="button" class="btn btn-secondary" onclick={() => (asking = false)}>{m.cancel()}</button>
      {#if phase === "failed" && !downloads.offline}
        <button
          type="button"
          class="btn btn-secondary"
          onclick={() => {
            asking = false;
            downloads.retry();
          }}>{m.retry()}</button
        >
      {/if}
      <button type="button" class="btn btn-primary" onclick={remove}>{m.off_remove()}</button>
    {/snippet}
  </Modal>
{/if}

<style>
  .download {
    position: relative;
  }
  .download:disabled {
    opacity: 0.5;
  }
  .download.done,
  .download.done:hover {
    background: var(--fj-block);
    color: var(--fj-on-block);
    box-shadow: none;
  }
  .download.loading {
    box-shadow: none;
    background: transparent;
  }
  .ring {
    position: absolute;
    inset: 0;
    width: 44px;
    height: 44px;
    transform: rotate(-90deg);
    fill: none;
    stroke: var(--fj-text);
    stroke-width: 3;
  }
  .ring .rest {
    stroke: color-mix(in srgb, var(--fj-text) 16%, transparent);
  }
  .mark {
    position: absolute;
    top: -2px;
    right: -2px;
    width: 18px;
    height: 18px;
    border-radius: 9px;
    background: var(--fj-text);
    color: var(--fj-bg);
    font-size: 12px;
    font-weight: 700;
    line-height: 18px;
  }
  .body {
    margin: 0;
  }
</style>
