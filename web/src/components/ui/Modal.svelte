<script lang="ts">
  // A modal dialog: title, scrolling body, optional footer with the actions.
  // Escape and a click on the backdrop close it. With `sheet` it sits at the bottom edge on phones
  // and leaves its height to the caller (--modal-max-height and friends).
  // While `locked` it can't be closed by the person.
  import { onMount, type Snippet } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import Icon from "./Icon.svelte";

  let {
    title,
    subtitle = "",
    width = 640,
    onclose,
    children,
    footer,
    sheet = false,
    locked = false,
    class: extra = "",
    ondragover,
    ondrop,
  }: {
    title: string;
    subtitle?: string;
    /** Widest the dialog gets, in px. */
    width?: number;
    onclose: () => void;
    children: Snippet;
    footer?: Snippet;
    sheet?: boolean;
    locked?: boolean;
    /** For the caller's own styles. */
    class?: string;
    ondragover?: (e: DragEvent) => void;
    ondrop?: (e: DragEvent) => void;
  } = $props();

  let dialog: HTMLDialogElement;
  const id = `modal-${Math.random().toString(36).slice(2, 8)}`;

  onMount(() => {
    dialog.showModal();
  });

  export function close() {
    dialog.close();
  }

  function backdrop(e: MouseEvent) {
    if (e.target === dialog && !locked) dialog.close();
  }

  // Escape; the key itself too, as browsers don't let `cancel` be refused twice in a row.
  // It is heard on the window: with its buttons disabled the focus may be on the page.
  function refuse(e: Event) {
    if (locked && (!(e instanceof KeyboardEvent) || e.key === "Escape")) e.preventDefault();
  }

  function closed() {
    // Closed all the same (e.g. the back gesture on Android): it comes back.
    if (locked) dialog.showModal();
    else onclose();
  }
</script>

<svelte:window onkeydown={refuse} />

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions (Escape closes a modal dialog natively) -->
<dialog bind:this={dialog} class={["modal card", sheet && "sheet", extra]} style:--w="{width}px" aria-labelledby={id} onclose={closed} oncancel={refuse} onclick={backdrop} {ondragover} {ondrop}>
  <header>
    <div class="titles">
      <h2 {id}>{title}</h2>
      {#if subtitle}<p class="muted sub">{subtitle}</p>{/if}
    </div>
    <button type="button" class="close" aria-label={m.cover_close()} disabled={locked} onclick={() => dialog.close()}><Icon name="close" /></button>
  </header>
  <div class="body">{@render children()}</div>
  {#if footer}<footer>{@render footer()}</footer>{/if}
</dialog>

<style>
  .modal {
    padding: 0;
    border: 0;
    color: var(--fj-text);
    width: min(var(--w), calc(100vw - 24px));
    max-height: min(90dvh, 920px);
    flex-direction: column;
    overflow: hidden;
  }
  .modal[open] {
    display: flex;
  }
  .modal::backdrop {
    background: rgb(0 0 0 / 0.5);
  }
  header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    padding: 20px 14px 8px 24px;
  }
  .titles {
    min-width: 0;
  }
  h2 {
    font-size: 22px;
    overflow-wrap: anywhere;
  }
  .sub {
    margin: 2px 0 0;
    overflow-wrap: anywhere;
  }
  .close {
    flex-shrink: 0;
    width: 44px;
    height: 44px;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .close:disabled {
    opacity: 0.5;
  }
  .close:hover:not(:disabled) {
    background: var(--fj-bg);
    color: var(--fj-text);
  }
  .body {
    overflow-y: auto;
    overscroll-behavior: contain;
    padding: 8px 24px 20px;
    display: flex;
    flex-direction: column;
    gap: 16px;
    min-height: 0;
  }
  footer {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: 10px 12px;
    padding: 14px 24px 18px;
    border-top: 1px solid var(--fj-line);
  }
  @media (max-width: 720px) {
    .modal {
      max-height: 94dvh;
    }
    header {
      padding-left: 18px;
    }
    .body {
      padding: 6px 18px 18px;
    }
    footer {
      padding: 12px 18px 16px;
    }
  }

  .sheet {
    width: min(var(--w), calc(100vw - 32px));
    max-height: var(--modal-max-height);
  }
  .sheet header {
    padding: 20px 20px 8px 24px;
  }
  .sheet h2 {
    overflow-wrap: normal;
  }
  .sheet .body {
    padding: 4px 24px var(--modal-body-bottom);
    gap: 14px;
  }
  .sheet footer {
    gap: 10px;
    padding: 12px 24px 20px;
  }
  @media (max-width: 720px) {
    /* A sheet from the bottom edge. */
    .modal.sheet {
      width: 100%;
      max-width: none;
      max-height: var(--modal-max-height-phone);
      margin: auto 0 0;
      border-radius: 24px 24px 0 0;
    }
    .sheet header {
      padding: 14px 8px 4px 20px;
    }
    .sheet .body {
      padding: 4px 16px var(--modal-body-bottom-phone);
    }
    .sheet footer {
      padding: 12px 16px calc(16px + env(safe-area-inset-bottom));
    }
  }
</style>
