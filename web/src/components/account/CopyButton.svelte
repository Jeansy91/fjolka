<script lang="ts">
  // Copies a text and says so on the button itself: a toast would lie behind a dialog.
  import { onDestroy } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import Icon from "../ui/Icon.svelte";

  let { text }: { text: string } = $props();

  let copied = $state(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  onDestroy(() => clearTimeout(timer));

  let button: HTMLButtonElement;

  // Without HTTPS there is no navigator.clipboard. The field sits next to the button, so inside
  // the dialog: the focus of a modal one can't leave it.
  function copyByCommand() {
    const field = document.createElement("textarea");
    field.value = text;
    field.readOnly = true; // no keyboard on phones
    field.className = "visually-hidden";
    button.after(field);
    field.select();
    field.setSelectionRange(0, text.length);
    let done = false;
    try {
      done = document.execCommand("copy");
    } catch {
      /* not allowed: the text can still be selected by hand */
    }
    field.remove();
    button.focus({ preventScroll: true });
    return done;
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      if (!copyByCommand()) return;
    }
    copied = true;
    clearTimeout(timer);
    timer = setTimeout(() => (copied = false), 2000);
  }
</script>

<button bind:this={button} type="button" class="btn btn-secondary" onclick={copy}>
  <Icon name={copied ? "check" : "copy"} />
  <span aria-live="polite">{copied ? m.apps_copied() : m.apps_copy()}</span>
</button>
