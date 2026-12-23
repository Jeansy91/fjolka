<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { accountError } from "../lib/api";
  import { prefs } from "../lib/prefs.svelte";
  import { session } from "../lib/session.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import LoginBackdrop from "../components/shell/LoginBackdrop.svelte";
  import LogoMark from "../components/shell/LogoMark.svelte";

  // One form for both first-run setup and normal sign-in.
  let { mode }: { mode: "setup" | "login" } = $props();

  let username = $state("");
  let password = $state("");
  let displayName = $state("");
  let setupToken = $state("");
  let error = $state("");
  let busy = $state(false);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = "";
    try {
      if (mode === "setup") await session.setup(username, password, displayName, setupToken);
      else await session.login(username, password);
    } catch (err) {
      error = m[accountError(err)]();
      password = "";
    } finally {
      busy = false;
    }
  }
</script>

<LoginBackdrop />

<div class="wrap">
  <div class="tools">
    <button type="button" class="icon-btn" aria-label={m.language_switch()} title={m.language_switch()} onclick={() => prefs.toggleLocale()}>
      <span class="lang">{prefs.locale === "de" ? "EN" : "DE"}</span>
    </button>
    <button
      type="button"
      class="icon-btn"
      aria-label={prefs.mode === "light" ? m.mode_to_dark() : m.mode_to_light()}
      onclick={() => prefs.toggleMode()}
    >
      <Icon name={prefs.mode === "light" ? "moon" : "sun"} />
    </button>
  </div>

  <main class="card box">
    <div class="wordmark"><LogoMark size={30} />fjolka</div>
    <h1>{mode === "setup" ? m.setup_title() : m.login_title()}</h1>
    {#if mode === "setup"}<p class="muted">{m.setup_body()}</p>{/if}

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
</style>
