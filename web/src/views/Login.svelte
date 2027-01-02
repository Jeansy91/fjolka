<script lang="ts">
  import { onMount, tick, untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, accountError, ApiError } from "../lib/api";
  import { currentPasskeySupport, passkeyCancelled } from "../lib/passkeys";
  import { prefs } from "../lib/prefs.svelte";
  import { session } from "../lib/session.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import LoginBackdrop from "../components/shell/LoginBackdrop.svelte";
  import LogoMark from "../components/shell/LogoMark.svelte";
  import ModeMenu from "../components/shell/ModeMenu.svelte";

  // One form for both first-run setup and normal sign-in. With two-factor sign-in the same card
  // asks for the code in a second step; a passkey replaces both.
  let { mode }: { mode: "setup" | "login" } = $props();

  let username = $state("");
  let password = $state("");
  let displayName = $state("");
  let setupToken = $state("");
  let error = $state("");
  let busy = $state(false);

  // Step two: username and password stay in memory for the second request.
  let needsCode = $state(false);
  let recovery = $state(false);
  let code = $state("");
  let codeInput = $state<HTMLInputElement>();
  let passwordInput = $state<HTMLInputElement>();

  // Asked each time the page shows: a passkey may have been added since the app started.
  let hasPasskeys = $state(false);
  let cancelled = $state(false);
  onMount(() => {
    if (untrack(() => mode) !== "login" || currentPasskeySupport() !== "ok") return;
    api
      .authStatus()
      .then((s) => (hasPasskeys = s.passkeys === true))
      .catch(() => {});
  });

  async function submit(e?: SubmitEvent) {
    e?.preventDefault();
    if (busy) return;
    busy = true;
    error = "";
    cancelled = false;
    try {
      if (mode === "setup") await session.setup(username, password, displayName, setupToken);
      else await session.login(username, password, needsCode ? code.replace(/\s/g, "") : undefined);
    } catch (err) {
      const reason = err instanceof ApiError ? err.code : undefined;
      if (reason === "two_factor_required" && !needsCode) {
        needsCode = true;
      } else {
        error = m[accountError(err)]();
        if (!needsCode) password = "";
        else if (reason === "two_factor_invalid") {
          code = "";
          await tick();
          codeInput?.focus();
        } else if (err instanceof ApiError && err.status === 401) {
          // The password no longer holds.
          await back();
          password = "";
        }
      }
    } finally {
      busy = false;
    }
  }

  // Six digits are a whole code from the app.
  function typed() {
    if (!recovery && /^\d{6}$/.test(code.replace(/\s/g, ""))) submit();
  }

  function switchCode() {
    recovery = !recovery;
    code = "";
    error = "";
  }

  async function back() {
    needsCode = false;
    recovery = false;
    code = "";
    await tick();
    passwordInput?.focus();
  }

  async function passkey() {
    busy = true;
    error = "";
    cancelled = false;
    try {
      await session.passkeyLogin();
    } catch (err) {
      if (passkeyCancelled(err)) cancelled = true;
      else error = err instanceof ApiError ? m[accountError(err)]() : m.passkey_browser_failed();
    } finally {
      busy = false;
    }
  }

  const focus = (el: HTMLElement) => el.focus();
</script>

<LoginBackdrop />

<div class="wrap">
  <div class="tools">
    <button type="button" class="icon-btn" aria-label={m.language_switch()} title={m.language_switch()} onclick={() => prefs.toggleLocale()}>
      <span class="lang">{prefs.locale === "de" ? "EN" : "DE"}</span>
    </button>
    <ModeMenu />
  </div>

  <main class="card box">
    <div class="wordmark"><LogoMark size={30} />fjolka</div>
    <h1>{mode === "setup" ? m.setup_title() : needsCode ? m.two_factor_title() : m.login_title()}</h1>
    {#if mode === "setup"}<p class="muted">{m.setup_body()}</p>{/if}

    {#if needsCode}
      <p class="muted">{recovery ? m.two_factor_recovery_body() : m.two_factor_login_body()}</p>
      <form onsubmit={submit}>
        {#key recovery}
          <label>
            <span>{recovery ? m.two_factor_recovery_code() : m.two_factor_code()}</span>
            <input
              class:digits={!recovery}
              bind:this={codeInput}
              bind:value={code}
              oninput={typed}
              autocomplete="one-time-code"
              inputmode={recovery ? "text" : "numeric"}
              autocapitalize="none"
              spellcheck="false"
              required
              maxlength={recovery ? 32 : 7}
              {@attach focus}
            />
          </label>
        {/key}
        {#if error}<p class="error" role="alert">{error}</p>{/if}
        <button type="submit" class="btn btn-primary" disabled={busy}>{m.login_submit()}</button>
        <div class="links">
          <button type="button" class="link" onclick={switchCode}>{recovery ? m.two_factor_use_app() : m.two_factor_use_recovery()}</button>
          <button type="button" class="link" onclick={back}>{m.two_factor_back()}</button>
        </div>
      </form>
    {:else}
    <form onsubmit={submit}>
      {#if mode === "setup"}
        <label>
          <span>{m.setup_token()}</span>
          <input bind:value={setupToken} autocomplete="off" autocapitalize="none" spellcheck="false" required maxlength="128" />
          <small class="muted">{m.setup_token_hint()}</small>
        </label>
      {/if}
      <label>
        <span>{m.username()}</span>
        <input bind:value={username} autocomplete="username" autocapitalize="none" spellcheck="false" required maxlength="64" />
      </label>
      {#if mode === "setup"}
        <label>
          <span>{m.display_name()}</span>
          <input bind:value={displayName} autocomplete="name" maxlength="64" />
          <small class="muted">{m.display_name_hint()}</small>
        </label>
      {/if}
      <label>
        <span>{m.password()}</span>
        <input
          type="password"
          bind:this={passwordInput}
          bind:value={password}
          autocomplete={mode === "setup" ? "new-password" : "current-password"}
          required
          minlength={mode === "setup" ? 8 : undefined}
        />
        {#if mode === "setup"}<small class="muted">{m.password_hint()}</small>{/if}
      </label>
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <button type="submit" class="btn btn-primary" disabled={busy}>
        {mode === "setup" ? m.setup_submit() : m.login_submit()}
      </button>
    </form>
    {#if hasPasskeys}
      <button type="button" class="btn btn-secondary passkey" disabled={busy} onclick={passkey}>
        <Icon name="lock" />{m.passkey_login()}
      </button>
    {/if}
    {#if cancelled}<p class="muted quiet" role="status">{m.passkey_cancelled()}</p>{/if}
    {/if}
  </main>
</div>

<style>
  .wrap {
    min-height: 100vh;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 24px 16px;
    position: relative;
    z-index: 1;
  }
  .tools {
    position: fixed;
    top: 16px;
    right: 16px;
    z-index: 2;
    display: flex;
    gap: 8px;
  }
  .lang {
    font-size: 13px;
    font-weight: 700;
  }
  .box {
    width: 100%;
    max-width: 420px;
    padding: 36px 32px;
    display: flex;
    flex-direction: column;
    gap: 14px;
    box-shadow: 0 24px 60px -20px rgb(0 0 0 / 0.35);
  }
  .wordmark {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 26px;
    font-weight: 700;
    letter-spacing: -0.03em;
    margin-bottom: 12px;
  }
  h1 {
    font-size: 28px;
  }
  p {
    margin: 0;
  }
  form {
    display: flex;
    flex-direction: column;
    gap: 16px;
    margin-top: 8px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  small {
    font-weight: 400;
    font-size: 13px;
  }
  .error {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .btn {
    margin-top: 4px;
  }
  input.digits {
    text-align: center;
    letter-spacing: 0.3em;
    font-variant-numeric: tabular-nums;
  }
  .passkey {
    margin: 0;
    flex-shrink: 0;
  }
  .quiet {
    font-size: 14px;
    text-align: center;
  }
  .links {
    display: flex;
    flex-direction: column;
    align-items: center;
    margin-top: -8px;
  }
  /* Looks like a link, is a button of touch size. */
  .link {
    min-height: 44px;
    padding: 0 8px;
    border: 0;
    background: transparent;
    font-size: 14px;
    font-weight: 600;
    text-decoration: underline;
    text-underline-offset: 3px;
  }
</style>
