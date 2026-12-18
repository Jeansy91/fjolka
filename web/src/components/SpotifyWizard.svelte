<script lang="ts">
  // A guide that walks a person through linking their own Spotify account: create a small Spotify app
  // (Premium needed), paste its Client ID, sign in at Spotify, paste the address the browser ended up on.
  // The Client ID is saved at step 3, so closing the guide loses nothing; opening it again carries on.
  import { onDestroy, onMount } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, ApiError, type SpotifyConnection } from "../lib/api";
  import { importErrorText } from "../lib/playlistImport";
  import { toast } from "../lib/toast.svelte";
  import Icon from "./Icon.svelte";
  import Modal from "./Modal.svelte";

  let { onclose, onpick, ondone }: { onclose: () => void; onpick?: () => void; ondone?: () => void } = $props();

  const OWN = `${location.origin}/api/spotify/callback`;
  const SECURE = location.protocol === "https:";
  const DASHBOARD = "https://developer.spotify.com/dashboard";

  let conn = $state<SpotifyConnection | null>(null);
  let step = $state(0); // 0: still loading
  // The redirect address: this Fjolka's own callback on https (Spotify then sends the browser back here
  // and the connection finishes by itself), else the loopback address and a pasted result. Can be changed.
  let useOther = $state(false);
  let otherUri = $state("");
  let poll: ReturnType<typeof setInterval> | undefined;
  let failedLoad = $state(false);

  let clientId = $state("");
  let authorizeUrl = $state("");
  let preparing = $state(false);
  let pasted = $state("");
  let busy = $state(false);
  let error = $state("");
  let errorCode = $state("");

  onMount(() => {
    api
      .spotifyConnection()
      .then((c) => {
        conn = c;
        clientId = c.clientId;
        const base = SECURE ? OWN : c.defaultRedirectUri;
        if (c.customRedirect && c.customRedirect !== base) {
          useOther = true;
          otherUri = c.customRedirect;
        }
        step = c.connected ? 6 : c.configured ? 4 : 1;
        if (step === 4) go(4);
      })
      .catch(() => (failedLoad = true));
  });

  const base = $derived(SECURE ? OWN : (conn?.defaultRedirectUri ?? "http://127.0.0.1:8888/callback"));
  const redirect = $derived(useOther ? otherUri.trim() : base);
  const redirectOk = $derived(/^https:\/\/[^\s/]+(\/\S*)?$/.test(redirect) || /^http:\/\/(127\.0\.0\.1|\[::1\]):\d+(\/\S*)?$/.test(redirect));
  // On this Fjolka's own address the browser comes back here and nothing has to be pasted.
  const auto = $derived(redirect === OWN);
  const TOTAL = $derived(auto ? 4 : 5);
  const idOk = $derived(/^[0-9a-f]{32}$/i.test(clientId.trim()));
  const idShown = $derived(clientId.trim().length > 0 && !idOk);

  async function prepare() {
    preparing = true;
    authorizeUrl = "";
    try {
      authorizeUrl = (await api.spotifyConnect()).authorizeUrl;
    } catch (e) {
      error = errorText(e);
    } finally {
      preparing = false;
    }
  }

  function go(n: number) {
    error = "";
    errorCode = "";
    step = n;
    if (n === 4) prepare();
    clearInterval(poll);
    if (n === 4 && auto) {
      // The browser lands on Fjolka in the Spotify tab; here we notice that the connection is there.
      poll = setInterval(async () => {
        try {
          const c = await api.spotifyConnection();
          if (c.connected) {
            clearInterval(poll);
            conn = c;
            step = 6;
            ondone?.();
          }
        } catch {
          /* keep waiting */
        }
      }, 3000);
    }
  }
  onDestroy(() => clearInterval(poll));

  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      toast.show(m.apps_copied());
    } catch {
      /* no clipboard access (plain HTTP): the text is selectable */
    }
  }

  function errorText(e: unknown): string {
    errorCode = e instanceof ApiError ? (e.code ?? "") : "";
    switch (errorCode) {
      case "spotify_bad_state":
        return m.sp_err_state();
      case "spotify_denied":
        return m.sp_err_denied();
      case "spotify_code_rejected":
        return m.sp_err_code({ uri: redirect });
      case "spotify_bad_address":
        return m.sp_err_address();
      case "invalid_client_id":
        return m.sp_err_client();
      case "spotify_no_app":
        return m.sp_err_no_app();
    }
    return importErrorText(e);
  }

  async function saveId() {
    busy = true;
    error = "";
    try {
      conn = await api.setSpotifyApp(clientId.trim(), redirect === (conn?.defaultRedirectUri ?? "") ? "" : redirect);
      go(4);
    } catch (e) {
      error = errorText(e);
    } finally {
      busy = false;
    }
  }

  async function connect(e?: SubmitEvent) {
    e?.preventDefault();
    if (!pasted.trim() || busy) return;
    busy = true;
    error = "";
    try {
      conn = await api.spotifyCallback(pasted.trim());
      pasted = "";
      step = 6;
      toast.show(m.sp_toast_connected());
      ondone?.();
    } catch (err) {
      error = errorText(err);
    } finally {
      busy = false;
    }
  }

  const title = $derived(
    [m.sp_w_title(), m.sp_w1_title(), m.sp_w2_title(), m.sp_w3_title(), m.sp_w4_title(), m.sp_w5_title(), m.sp_w6_title()][step] ?? m.sp_w_title(),
  );
</script>

<Modal title={m.sp_w_title()} subtitle={step >= 1 && step <= TOTAL ? m.sp_w_step({ n: String(step), total: String(TOTAL) }) : ""} width={520} {onclose}>
  {#if failedLoad}
    <p class="error" role="alert">{m.error_generic()}</p>
  {:else if step > 0}
    {#if step <= TOTAL}
      <div class="progress" aria-hidden="true">
        <span class="dots">
          {#each Array.from({ length: TOTAL }, (_, i) => i + 1) as n (n)}<span class="dot" class:on={n <= step}></span>{/each}
        </span>
      </div>
    {/if}
    <h3>{title}</h3>

    {#if step === 1}
      <ul class="facts">
        <li><Icon name="check" size={20} /><span>{m.sp_w1_a()}</span></li>
        <li><Icon name="clock" size={20} /><span>{m.sp_w1_b()}</span></li>
        <li><Icon name="lock" size={20} /><span>{m.sp_w1_c()}</span></li>
      </ul>
    {:else if step === 2}
      <a class="btn btn-secondary open" href={DASHBOARD} target="_blank" rel="noopener noreferrer">
        <Icon name="external" size={18} />{m.sp_w2_open()}
      </a>
      <ol class="steps">
        <li><span class="n num" aria-hidden="true">1</span><span>{m.sp_w2_s1()}</span></li>
        <li><span class="n num" aria-hidden="true">2</span><span>{m.sp_w2_s2()}</span></li>
        <li>
          <span class="n num" aria-hidden="true">3</span>
          <span class="grow">
            {m.sp_w2_s3()}
            <span class="copyfield">
              <code class="value num">{#each (redirect || "…").split("/") as part, i}{#if i > 0}/<wbr />{/if}{part}{/each}</code>
              <button type="button" class="btn btn-quiet" disabled={!redirectOk} onclick={() => copy(redirect)}><Icon name="copy" size={18} />{m.apps_copy()}</button>
            </span>
            <button type="button" class="btn btn-quiet other" aria-pressed={useOther} onclick={() => (useOther = !useOther)}>
              <Icon name={useOther ? "check" : "link"} size={18} />{m.sp_w2_other()}
            </button>
            {#if useOther}
              <span class="otherbox">
                <label for="sp-other">{m.sp_w2_other_label()}</label>
                <input id="sp-other" bind:value={otherUri} class="num" autocomplete="off" autocapitalize="off" spellcheck="false" maxlength="512"
                  placeholder="https://music.example.com/api/spotify/callback" aria-invalid={otherUri && !redirectOk ? "true" : undefined} />
                <span class="note" class:bad={!!otherUri && !redirectOk}>{otherUri && !redirectOk ? m.sp_w2_other_bad() : m.sp_w2_other_hint()}</span>
              </span>
            {/if}
          </span>
        </li>
        <li><span class="n num" aria-hidden="true">4</span><span>{m.sp_w2_s4()}</span></li>
        <li><span class="n num" aria-hidden="true">5</span><span>{m.sp_w2_s5()}</span></li>
      </ol>
    {:else if step === 3}
      <p class="muted text">{m.sp_w3_text()}</p>
      <div class="field">
        <label for="sp-client">{m.sp_w3_label()}</label>
        <input
          id="sp-client"
          bind:value={clientId}
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          maxlength="64"
          class="num"
          aria-invalid={idShown ? "true" : undefined}
          aria-describedby="sp-client-note"
        />
        <p class="note" id="sp-client-note" class:bad={idShown} role={idShown ? "alert" : undefined}>{idShown ? m.sp_w3_invalid() : ""}</p>
      </div>
    {:else if step === 4}
      <p class="text">{m.sp_w4_text()}</p>
      {#if authorizeUrl}
        <a class="btn btn-primary open" href={authorizeUrl} target="_blank" rel="noopener noreferrer">
          <Icon name="external" size={18} />{m.sp_w4_button()}
        </a>
      {:else}
        <button type="button" class="btn btn-primary open" disabled>{preparing ? m.sp_w4_preparing() : m.sp_w4_button()}</button>
      {/if}
      <p class="expect"><Icon name="clock" size={20} /><span>{auto ? m.sp_w4_expect_auto() : m.sp_w4_expect()}</span></p>
    {:else if step === 5}
      <form id="sp-connect" onsubmit={connect}>
        <p class="muted text">{m.sp_w5_text()}</p>
        <div class="field">
          <label for="sp-address">{m.sp_w5_label()}</label>
          <!-- svelte-ignore a11y_autofocus (the step asks for exactly this one thing) -->
          <input
            id="sp-address"
            bind:value={pasted}
            type="text"
            inputmode="url"
            autocomplete="off"
            autocapitalize="off"
            spellcheck="false"
            autofocus
            placeholder={m.sp_w5_placeholder()}
            aria-invalid={error ? "true" : undefined}
          />
        </div>
      </form>
    {:else if step === 6}
      <p class="text">{m.sp_w6_text({ name: conn?.displayName ?? "" })}</p>
    {/if}

    {#if error}
      <div class="error" role="alert">
        <span>{error}</span>
        {#if errorCode === "spotify_bad_state" || errorCode === "spotify_denied"}
          <button type="button" class="btn btn-secondary" onclick={() => go(4)}>{m.sp_repeat4()}</button>
        {/if}
      </div>
    {/if}
  {/if}
  {#snippet footer()}
    {#if step === 1}
      <button type="button" class="btn btn-secondary" onclick={onclose}>{m.cancel()}</button>
      <button type="button" class="btn btn-primary" onclick={() => go(2)}>{m.next()}</button>
    {:else if step === 2 || step === 3 || step === 4}
      <button type="button" class="btn btn-secondary" onclick={() => go(step - 1)}>{m.sp_w_back()}</button>
      {#if step === 3}
        <button type="button" class="btn btn-primary" disabled={!idOk || !redirectOk || busy} onclick={saveId}>{m.next()}</button>
      {:else}
        {#if !(step === 4 && auto)}
          <button type="button" class="btn btn-primary" disabled={step === 4 && !authorizeUrl} onclick={() => go(step + 1)}>{m.next()}</button>
        {/if}
      {/if}
    {:else if step === 5}
      <button type="button" class="btn btn-secondary" onclick={() => go(4)}>{m.sp_w_back()}</button>
      <button type="submit" form="sp-connect" class="btn btn-primary" disabled={!pasted.trim() || busy}>{busy ? m.sp_w5_busy() : m.sp_w5_submit()}</button>
    {:else if step === 6}
      <button type="button" class="btn btn-secondary" onclick={onclose}>{m.sp_w_done()}</button>
      {#if onpick}<button type="button" class="btn btn-primary" onclick={onpick}>{m.sp_pick()}</button>{/if}
    {/if}
  {/snippet}
</Modal>

<style>
  h3 {
    margin: 0;
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  .progress {
    display: flex;
    align-items: center;
    justify-content: flex-start;
    gap: 12px;
    min-height: 26px;
    font-size: 14px;
  }
  .dots {
    display: flex;
    gap: 6px;
  }
  .dot {
    width: 10px;
    height: 10px;
    border-radius: 5px;
    background: var(--fj-track);
  }
  .dot.on {
    background: var(--fj-block);
  }
  .text,
  .note {
    margin: 0;
    line-height: 1.45;
  }
  .note {
    font-size: 13.5px;
    min-height: 1.45em;
  }
  .note.bad {
    font-weight: 600;
  }
  .facts,
  .steps {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .facts li {
    display: flex;
    gap: 12px;
    align-items: flex-start;
    padding: 12px 14px;
    border-radius: 18px;
    background: var(--fj-bg);
    line-height: 1.4;
  }
  .facts :global(svg) {
    flex-shrink: 0;
    margin-top: 1px;
  }
  .steps li {
    display: flex;
    gap: 12px;
    align-items: flex-start;
    line-height: 1.45;
  }
  .grow {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .n {
    width: 28px;
    height: 28px;
    border-radius: 14px;
    flex-shrink: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: var(--fj-tint);
    font-size: 14px;
    font-weight: 700;
  }
  .open {
    align-self: flex-start;
    text-decoration: none;
  }
  .copyfield {
    display: flex;
    align-items: center;
    gap: 8px;
    background: var(--fj-bg);
    border-radius: 18px;
    padding: 4px 4px 4px 16px;
  }
  .copyfield .value {
    flex: 1;
    min-width: 0;
    overflow-wrap: break-word;
    user-select: all;
    font-size: 14.5px;
  }
  .other {
    align-self: flex-start;
    gap: 8px;
  }
  .otherbox {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
    padding: 0 14px;
  }
  .field,
  form {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  form {
    gap: 14px;
  }
  label {
    font-weight: 600;
    font-size: 14px;
  }
  .expect {
    margin: 0;
    display: flex;
    gap: 10px;
    align-items: flex-start;
    padding: 12px 14px;
    border-radius: 18px;
    background: var(--fj-alt-tint);
    font-size: 14px;
    line-height: 1.45;
  }
  .expect :global(svg) {
    flex-shrink: 0;
    margin-top: 1px;
  }
  .error {
    margin: 0;
    padding: 10px 14px;
    border-radius: 14px;
    background: var(--fj-tint);
    font-size: 14px;
    font-weight: 600;
    line-height: 1.4;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 10px;
  }
</style>
