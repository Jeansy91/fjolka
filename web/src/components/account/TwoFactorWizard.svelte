<script lang="ts">
  // Turning on two-factor sign-in: password, QR code, first code, recovery codes. Secret and codes
  // live only in this component and are gone when it closes. While the codes are on screen (and while
  // the server switches 2FA on) the dialog can't be closed by accident.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, accountError } from "../../lib/api";
  import { findNativeApp } from "../../lib/player/nativeBridge";
  import WizardFrame from "../ui/WizardFrame.svelte";
  import CopyButton from "./CopyButton.svelte";
  import QrCode from "./QrCode.svelte";
  import RecoveryCodes from "./RecoveryCodes.svelte";

  let { onclose, onenabled }: { onclose: () => void; onenabled: () => void } = $props();

  let step = $state(1);
  let password = $state("");
  let secret = $state("");
  let uri = $state("");
  let code = $state("");
  let codes = $state<string[]>([]);
  let saved = $state(false);
  let busy = $state(false);
  let error = $state("");

  const titles = $derived([m.tfa_w_need_title(), m.tfa_w_scan_title(), m.tfa_w_code_title(), m.tfa_w_codes_title()]);
  const grouped = $derived(secret.replace(/(.{4})/g, "$1 ").trim());

  async function start(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = "";
    try {
      ({ secret, uri } = await api.twoFactorSetup(password));
      password = "";
      step = 2;
    } catch (err) {
      error = m[accountError(err)]();
    }
    busy = false;
  }

  async function enable(e: SubmitEvent) {
    e.preventDefault();
    const value = code.replace(/\s/g, "");
    if (busy || !value) return;
    busy = true;
    error = "";
    try {
      codes = (await api.twoFactorEnable(value)).recoveryCodes;
      secret = uri = code = "";
      step = 4;
      onenabled();
    } catch (err) {
      error = m[accountError(err)]();
      code = "";
    }
    busy = false;
  }

  function back() {
    error = "";
    code = "";
    step -= 1;
  }

  const focus = (el: HTMLElement) => el.focus();
</script>

<WizardFrame title={m.two_factor_title()} {step} total={4} heading={titles[step - 1]} {onclose} locked={step === 4 || (step === 3 && busy)}>
  {#if step === 1}
    <p class="text">{m.tfa_w_need_text()}</p>
    <form id="tfa-form" onsubmit={start}>
      <label>
        <span>{m.current_password()}</span>
        <input type="password" bind:value={password} autocomplete="current-password" required {@attach focus} />
      </label>
    </form>
  {:else if step === 2}
    <p class="text">{m.tfa_w_scan_text()}</p>
    <QrCode text={uri} label={m.tfa_w_qr_alt()} />
    <!-- The app drops addresses with other schemes. -->
    {#if !findNativeApp()}<a class="btn btn-secondary in-app" href={uri}>{m.tfa_w_open_app()}</a>{/if}
    <div class="key">
      <span class="label">{m.tfa_w_key()}</span>
      <code data-testid="totp-secret">{grouped}</code>
      <CopyButton text={secret} />
    </div>
  {:else if step === 3}
    <p class="text">{m.tfa_w_code_text()}</p>
    <form id="tfa-form" onsubmit={enable}>
      <input
        class="code"
        bind:value={code}
        inputmode="numeric"
        autocomplete="one-time-code"
        maxlength="7"
        required
        aria-label={m.two_factor_app_code()}
        {@attach focus}
      />
    </form>
  {:else}
    <RecoveryCodes {codes} bind:saved />
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}

  {#snippet footer()}
    {#if step === 1}
      <button type="button" class="btn btn-secondary" onclick={onclose}>{m.cancel()}</button>
      <button type="submit" form="tfa-form" class="btn btn-primary" disabled={busy || !password}>{m.next()}</button>
    {:else if step === 2}
      <button type="button" class="btn btn-secondary" onclick={back}>{m.sp_w_back()}</button>
      <button type="button" class="btn btn-primary" onclick={() => (step = 3)}>{m.next()}</button>
    {:else if step === 3}
      <button type="button" class="btn btn-secondary" disabled={busy} onclick={back}>{m.sp_w_back()}</button>
      <button type="submit" form="tfa-form" class="btn btn-primary" disabled={busy || !code.trim()}>{m.tfa_w_enable()}</button>
    {:else}
      <button type="button" class="btn btn-primary" disabled={!saved} onclick={onclose}>{m.sp_w_done()}</button>
    {/if}
  {/snippet}
</WizardFrame>

<style>
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  input.code {
    text-align: center;
    letter-spacing: 0.3em;
    font-variant-numeric: tabular-nums;
  }
  .key {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
    flex-shrink: 0;
    padding: 14px 16px;
    border-radius: 18px;
    background: var(--fj-bg);
    text-align: center;
  }
  .label {
    font-size: 14px;
    font-weight: 600;
  }
  code {
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 17px;
    line-height: 1.6;
    overflow-wrap: anywhere;
    user-select: all;
  }
  /* The app is only at hand on a phone. */
  .in-app {
    display: none;
  }
  @media (max-width: 720px), (pointer: coarse) {
    .in-app {
      display: inline-flex;
      align-self: center;
      flex-shrink: 0;
    }
  }
</style>
