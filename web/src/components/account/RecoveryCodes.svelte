<script lang="ts">
  // The ten recovery codes, shown once: copy them, save them as a file, confirm that they are kept.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { findNativeApp } from "../../lib/player/nativeBridge";
  import { session } from "../../lib/session.svelte";
  import Icon from "../ui/Icon.svelte";
  import CopyButton from "./CopyButton.svelte";

  let { codes, saved = $bindable(false) }: { codes: string[]; saved?: boolean } = $props();

  function download() {
    const head = [m.tfa_codes_file_title(), `${session.user?.username ?? ""} · ${location.host}`];
    const url = URL.createObjectURL(new Blob([[...head, "", ...codes, ""].join("\n")], { type: "text/plain" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = "fjolka-recovery-codes.txt";
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  // Reloading or closing the tab would lose them.
  onMount(() => {
    const warn = (e: BeforeUnloadEvent) => {
      if (!saved) e.preventDefault();
    };
    addEventListener("beforeunload", warn);
    return () => removeEventListener("beforeunload", warn);
  });
</script>

<p class="text">{m.tfa_codes_use()}</p>
<ul class="codes">
  {#each codes as code (code)}<li>{code}</li>{/each}
</ul>
<div class="actions">
  <CopyButton text={codes.join("\n")} />
  <!-- The app's WebView has no download handler. -->
  {#if !findNativeApp()}
    <button type="button" class="btn btn-secondary" onclick={download}><Icon name="download" size={16} />{m.tfa_codes_download()}</button>
  {/if}
</div>
<label class="saved">
  <input type="checkbox" bind:checked={saved} />
  <span>{m.tfa_codes_saved()}</span>
</label>

<style>
  .text {
    margin: 0;
    line-height: 1.45;
  }
  .codes {
    list-style: none;
    margin: 0;
    padding: 14px 16px;
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 10px 12px;
    flex-shrink: 0;
    background: var(--fj-bg);
    border-radius: 18px;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 16px;
    text-align: center;
    user-select: text;
  }
  li {
    white-space: nowrap;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
  }
  label.saved {
    display: flex;
    flex-direction: row;
    align-items: center;
    gap: 12px;
    min-height: 44px;
    font-size: 15px;
    font-weight: 600;
    cursor: pointer;
  }
  input {
    flex-shrink: 0;
    width: 20px;
    height: 20px;
    margin: 0;
    accent-color: var(--fj-text);
  }
  @media (max-width: 380px) {
    .codes {
      font-size: 14px;
      padding: 12px 8px;
    }
  }
</style>
