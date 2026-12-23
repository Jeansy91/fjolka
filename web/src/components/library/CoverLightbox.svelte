<script lang="ts">
  // Simple preview of one cover at 512 px. Click anywhere or press Escape to close.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { coverUrl } from "../../lib/api";
  import Icon from "../ui/Icon.svelte";

  let { albumId, rev, title, onclose }: { albumId: number; rev: number; title: string; onclose: () => void } = $props();
  let dialog: HTMLDialogElement;

  onMount(() => dialog.showModal());
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions (Escape closes a modal dialog natively) -->
<dialog bind:this={dialog} class="lightbox" aria-label={title} {onclose} onclick={() => dialog.close()}>
  <img src={coverUrl(albumId, 512, rev)} alt={title} />
  <button type="button" class="icon-btn close" aria-label={m.cover_close()} onclick={() => dialog.close()}><Icon name="close" /></button>
</dialog>

<style>
  .lightbox {
    padding: 0;
    border: 0;
    background: transparent;
    overflow: visible;
    max-width: none;
    max-height: none;
  }
  .lightbox::backdrop {
    background: rgb(0 0 0 / 0.6);
  }
  img {
    display: block;
    width: min(512px, calc(100vw - 32px), calc(100dvh - 32px));
    aspect-ratio: 1 / 1;
    object-fit: contain;
    border-radius: var(--fj-radius-cover);
    background: var(--fj-track);
  }
  .close {
    position: absolute;
    top: 8px;
    right: 8px;
  }
</style>
