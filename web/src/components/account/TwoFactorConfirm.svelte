<script lang="ts">
  // Password and code for the two things that change a running two-factor sign-in: new recovery codes
  // (shown right here, and the dialog stays until they are confirmed as saved) and turning it off.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, accountError } from "../../lib/api";
  import Modal from "../ui/Modal.svelte";
  import RecoveryCodes from "./RecoveryCodes.svelte";

  let { action, onclose, onchanged }: { action: "codes" | "disable"; onclose: () => void; onchanged: () => void } = $props();

  let password = $state("");
  let code = $state("");
  let codes = $state<string[]>([]);
  let saved = $state(false);
  let busy = $state(false);
  let error = $state("");

  const title = $derived(action === "codes" ? m.tfa_new_codes() : m.tfa_disable_title());

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = "";
    try {
      if (action === "codes") {
        codes = (await api.newRecoveryCodes(password, code.trim())).recoveryCodes;
        password = code = "";
        onchanged();
      } else {
        await api.twoFactorDisable(password, code.trim());
        onchanged();
        onclose();
      }
    } catch (err) {
      error = m[accountError(err)]();
      code = "";
    }
    busy = false;
  }

  const focus = (el: HTMLElement) => el.focus();
</script>

<Modal {title} width={520} {onclose} locked={codes.length > 0 || busy}>
  {#if codes.length}
    <RecoveryCodes {codes} bind:saved />
  {:else}
    <p>{action === "codes" ? m.tfa_new_codes_hint() : m.tfa_disable_hint()}</p>
    <form id="tfa-confirm" onsubmit={submit}>
      <label>
        <span>{m.current_password()}</span>
        <input type="password" bind:value={password} autocomplete="current-password" required {@attach focus} />
      </label>
      <label>
        <span>{m.two_factor_any_code()}</span>
        <input bind:value={code} autocomplete="one-time-code" autocapitalize="none" spellcheck="false" required maxlength="32" />
      </label>
    </form>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
  {/if}
  {#snippet footer()}
    {#if codes.length}
      <button type="button" class="btn btn-primary" disabled={!saved} onclick={onclose}>{m.sp_w_done()}</button>
    {:else}
      <button type="button" class="btn btn-secondary" disabled={busy} onclick={onclose}>{m.cancel()}</button>
      <button type="submit" form="tfa-confirm" class="btn btn-primary" disabled={busy || !password || !code.trim()}>
        {action === "codes" ? m.tfa_new_codes_submit() : m.tfa_disable()}
      </button>
    {/if}
  {/snippet}
</Modal>

<style>
  p {
    margin: 0;
    line-height: 1.45;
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
  .error {
    padding: 10px 14px;
    border-radius: 14px;
    background: var(--fj-tint);
    font-size: 14px;
    font-weight: 600;
  }
</style>
