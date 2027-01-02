<script module lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import { ApiError } from "../../lib/api";

  /** What to tell about a failed connection. */
  export function errorText(err: unknown): string {
    const code = err instanceof ApiError ? err.code : undefined;
    switch (code) {
      case "invalid_url":
        return m.ma_err_invalid_url();
      case "unreachable":
        return m.ma_err_unreachable();
      case "too_old":
        return m.ma_err_too_old();
      case "token_invalid":
        return m.ma_err_token_invalid();
      case "token_rights":
        return m.ma_err_token_rights();
      case "invalid_fjolka_url":
        return m.ma_err_invalid_fjolka_url();
      case "source_failed": {
        // The server passes on what Music Assistant said.
        const e = err as ApiError;
        return `${m.ma_err_source_failed()} ${m.ma_err_source_detail({ message: String(e.data?.detail ?? e.message) })}`;
      }
      case "too_many_app_passwords":
        return m.ma_err_too_many_app_passwords();
      default:
        return m.error_generic();
    }
  }
</script>

<script lang="ts">
  // The guide that connects Music Assistant: its address, an access token and the address it reaches
  // Fjolka at. The token stays in this component.
  import { api, type MusicAssistantState } from "../../lib/api";
  import { errorStep, normalizeAddress } from "../../lib/musicAssistant";
  import Icon from "../ui/Icon.svelte";
  import WizardFrame from "../ui/WizardFrame.svelte";

  let {
    current,
    onsaved,
    onclose,
  }: {
    current: MusicAssistantState;
    onsaved: (state: MusicAssistantState) => void;
    onclose: () => void;
  } = $props();

  // The form starts from the setup it was opened for.
  // svelte-ignore state_referenced_locally
  const start = current;
  let url = $state(start.url);
  let token = $state("");
  let fjolkaUrl = $state(start.fjolkaUrl || start.suggestedFjolkaUrl);
  let step = $state(1);
  let busy = $state(false);
  let error = $state("");
  let done = $state<MusicAssistantState | null>(null);

  // The saved token only goes to the address it was made for.
  const canKeep = $derived(start.configured && normalizeAddress(url) === start.url);
  const ready = $derived(step === 1 ? !!url.trim() : step === 2 ? !!token.trim() || canKeep : !!fjolkaUrl.trim());
  const heading = $derived([m.ma_w1_title(), m.ma_w2_title(), m.ma_w3_title(), m.ma_w_done_title()][step - 1]);

  function go(to: number) {
    error = "";
    step = to;
  }

  async function next(e: SubmitEvent) {
    e.preventDefault();
    if (!ready || busy) return;
    if (step < 3) return go(step + 1);
    busy = true;
    error = "";
    url = normalizeAddress(url);
    fjolkaUrl = normalizeAddress(fjolkaUrl);
    try {
      done = await api.setMusicAssistant({ url, token: token.trim(), fjolkaUrl });
      token = "";
      onsaved(done);
      step = 4;
    } catch (err) {
      step = errorStep(err instanceof ApiError ? err.code : undefined);
      error = errorText(err);
    } finally {
      busy = false;
    }
  }
</script>

<WizardFrame title={m.ma_w_title()} {step} total={3} {heading} {onclose} locked={busy}>
  {#if done}
    {#if done.players.length}
      <p class="text" role="status">{m.ma_players({ n: String(done.players.length), names: done.players.join(", ") })}</p>
    {:else}
      <p class="text" role="status">{m.ma_no_players()}</p>
    {/if}
    <p class="text">{m.ma_w_done_pick()}</p>
    <p class="text">{m.ma_w_done_ha()}</p>
    <p class="expect"><Icon name="clock" size={20} /><span>{m.ma_w_done_library()}</span></p>
  {:else}
    <form id="ma-form" onsubmit={next}>
      {#if step === 1}
        <!-- svelte-ignore a11y_autofocus (the step asks for exactly this one thing) -->
        <input bind:value={url} type="text" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false" autofocus placeholder="http://192.168.1.20:8095" aria-label={m.ma_w1_label()} aria-invalid={error ? "true" : undefined} />
        <p class="muted note">{m.ma_w1_hint()}</p>
      {:else if step === 2}
        <ol class="steps">
          {#each [m.ma_w2_a(), m.ma_w2_b(), m.ma_w2_c(), m.ma_w2_d()] as item, i (i)}
            <li><span class="n num" aria-hidden="true">{i + 1}</span><span>{item}</span></li>
          {/each}
        </ol>
        <!-- svelte-ignore a11y_autofocus -->
        <input bind:value={token} type="password" autocomplete="off" autocapitalize="off" spellcheck="false" autofocus aria-label={m.ma_w2_label()} aria-invalid={error ? "true" : undefined} />
        {#if canKeep}<p class="muted note">{m.ma_w2_keep()}</p>{/if}
      {:else}
        <p class="text">{m.ma_w3_text()}</p>
        <!-- svelte-ignore a11y_autofocus -->
        <input bind:value={fjolkaUrl} type="text" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false" autofocus disabled={busy} aria-label={m.ma_w3_label()} aria-invalid={error ? "true" : undefined} />
        {#if busy}<p class="muted note" role="status">{m.ma_w_busy_note()}</p>{/if}
      {/if}
    </form>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
  {/if}
  {#snippet footer()}
    {#if done}
      <!-- svelte-ignore a11y_autofocus -->
      <button type="button" class="btn btn-primary" autofocus onclick={onclose}>{m.sp_w_done()}</button>
    {:else}
      {#if step === 1}
        <button type="button" class="btn btn-secondary" onclick={onclose}>{m.cancel()}</button>
      {:else}
        <button type="button" class="btn btn-secondary" disabled={busy} onclick={() => go(step - 1)}>{m.sp_w_back()}</button>
      {/if}
      <button type="submit" form="ma-form" class="btn btn-primary" disabled={!ready || busy}>{step < 3 ? m.next() : busy ? m.ma_w_busy() : m.ma_w_connect()}</button>
    {/if}
  {/snippet}
</WizardFrame>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
</style>
