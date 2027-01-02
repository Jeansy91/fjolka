<script lang="ts">
  // Name and password (and code), then the browser's own dialog. While that one is open, "cancel"
  // aborts it; while the server saves the passkey the dialog stays.
  import { onDestroy } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, accountError, ApiError } from "../../lib/api";
  import { describeDevice } from "../../lib/deviceName";
  import { createPasskey, passkeyCancelled, passkeyExists } from "../../lib/passkeys";
  import Modal from "../ui/Modal.svelte";

  let {
    needsCode,
    onclose,
    onadded,
    onunsure,
  }: {
    needsCode: boolean;
    onclose: () => void;
    onadded: () => void;
    /** No answer to saving: the list may or may not have it. */
    onunsure: () => void;
  } = $props();

  let name = $state(describeDevice(navigator.userAgent, navigator.maxTouchPoints).name.slice(0, 64));
  let password = $state("");
  let code = $state("");
  let phase = $state<"form" | "asking" | "device" | "saving">("form");
  let error = $state("");
  let cancelled = $state(false);
  let abort: AbortController | undefined;
  onDestroy(() => abort?.abort());

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (phase !== "form") return;
    phase = "asking";
    error = "";
    cancelled = false;
    const controller = (abort = new AbortController());
    try {
      const { ceremony, options } = await api.passkeyBegin(password, needsCode ? code.trim() : undefined);
      // A code counts only once: a second try needs the next one.
      code = "";
      if (controller.signal.aborted) return;
      phase = "device";
      const credential = await createPasskey(options, controller.signal);
      phase = "saving";
      await api.passkeyFinish(ceremony, name.trim(), credential);
      onadded();
      onclose();
    } catch (err) {
      code = "";
      if (phase === "saving") {
        // The device has made the passkey by now: say what became of it.
        const reason = accountError(err);
        if (!(err instanceof ApiError)) {
          error = m.pk_save_unknown();
          onunsure();
        } else error = reason === "error_generic" ? m.pk_not_saved() : `${m.pk_not_saved()} ${m[reason]()}`;
      } else if (passkeyCancelled(err)) cancelled = true;
      else if (passkeyExists(err)) error = m.pk_exists();
      else if (err instanceof ApiError) error = err.code === "invalid_name" ? m.pk_name_invalid() : m[accountError(err)]();
      else error = m.passkey_browser_failed();
      phase = "form";
    }
  }

  const focus = (el: HTMLElement) => el.focus();
</script>

<Modal title={m.pk_add()} width={520} {onclose} locked={phase === "saving"}>
  <form id="pk-form" onsubmit={submit}>
    <label>
      <span>{m.pk_name()}</span>
      <input bind:value={name} maxlength="64" required autocomplete="off" />
    </label>
    <label>
      <span>{m.current_password()}</span>
      <input type="password" bind:value={password} autocomplete="current-password" required {@attach focus} />
    </label>
    {#if needsCode}
      <label>
        <span>{m.two_factor_app_code()}</span>
        <input bind:value={code} inputmode="numeric" autocomplete="one-time-code" required maxlength="32" />
      </label>
    {/if}
  </form>
  {#if phase === "device"}<p class="muted" role="status">{m.pk_waiting()}</p>{/if}
  {#if cancelled}<p class="muted" role="status">{m.passkey_cancelled()}</p>{/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#snippet footer()}
    <button type="button" class="btn btn-secondary" disabled={phase === "saving"} onclick={onclose}>{m.cancel()}</button>
    <button type="submit" form="pk-form" class="btn btn-primary" disabled={phase !== "form" || !name.trim() || !password || (needsCode && !code.trim())}>
      {m.pk_continue()}
    </button>
  {/snippet}
</Modal>

<style>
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
  p {
    margin: 0;
  }
  .error {
    padding: 10px 14px;
    border-radius: 14px;
    background: var(--fj-tint);
    font-size: 14px;
    font-weight: 600;
  }
</style>
