<script lang="ts">
  // Asks which theme to make a playlist for, with suggestions and a live
  // preview of what the library has for it.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type ThemeDetail, type ThemePreview, type ThemeSuggestion } from "../../lib/api";
  import Modal from "../ui/Modal.svelte";
  import IconPicker from "./IconPicker.svelte";
  import ThemeIcon from "./ThemeIcon.svelte";

  let {
    suggestions = [],
    onclose,
    ondone,
  }: {
    suggestions?: ThemeSuggestion[];
    onclose: () => void;
    ondone: (t: ThemeDetail) => void;
  } = $props();

  let query = $state("");
  let preview = $state<ThemePreview | null>(null);
  let previewFailed = $state(false);
  let loading = $state(false);
  let busy = $state(false);
  let error = $state("");
  /** A picked icon stays when the text changes; null follows the preview. */
  let icon = $state<string | null>(null);
  let choosing = $state(false);
  const autoIcon = $derived(preview?.icon ?? "music");
  const pickerId = $props.id();

  const q = $derived(query.trim());

  // Typing waits a moment before asking, and an answer for older text is dropped.
  $effect(() => {
    const text = q;
    error = "";
    if (!text) {
      preview = null;
      previewFailed = false;
      loading = false;
      return;
    }
    loading = true;
    const ctrl = new AbortController();
    const timer = setTimeout(() => {
      api
        .themePreview(text, ctrl.signal)
        .then((p) => {
          preview = p;
          previewFailed = false;
          loading = false;
        })
        .catch((e) => {
          if (e.name === "AbortError") return;
          preview = null;
          previewFailed = true;
          loading = false;
        });
    }, 250);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  });

  const none = $derived(!loading && preview !== null && preview.trackCount === 0);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!q || busy) return;
    busy = true;
    error = "";
    try {
      ondone(await api.createTheme(q, undefined, icon ?? undefined));
    } catch (err) {
      error = err instanceof ApiError && err.status === 422 ? m.theme_no_match() : err instanceof ApiError && err.status === 409 ? m.theme_limit() : m.theme_create_failed();
      busy = false;
    }
  }
</script>

<Modal title={m.theme_dialog_title()} width={480} {onclose}>
  <form id="theme-form" onsubmit={submit}>
    <label>
      <span>{m.theme_dialog_label()}</span>
      <!-- svelte-ignore a11y_autofocus (the dialog asks for exactly this one thing) -->
      <input bind:value={query} required maxlength="100" autocomplete="off" autofocus placeholder={m.theme_dialog_placeholder()} />
    </label>

    {#if suggestions.length}
      <div class="chips" role="group" aria-label={m.theme_dialog_suggestions()}>
        {#each suggestions as s (s.key)}
          <button type="button" class="chip pick" class:on={q.toLowerCase() === s.name.toLowerCase()} onclick={() => (query = s.name)}>
            <ThemeIcon name={s.icon} size={18} />
            {s.name}
          </button>
        {/each}
      </div>
    {/if}

    <div class="icon-row">
      <span class="tile" aria-hidden="true"><ThemeIcon name={icon ?? autoIcon} size={24} /></span>
      <span class="icon-text">
        <span class="icon-title">{m.theme_icon()}</span>
        <span class="muted">{icon === null ? m.theme_icon_fits() : m.theme_icon_own()}</span>
      </span>
      <button type="button" class="btn btn-secondary" aria-expanded={choosing} aria-controls={pickerId} onclick={() => (choosing = !choosing)}>
        {m.theme_icon_choose()}
      </button>
    </div>
    <div id={pickerId} hidden={!choosing}>
      {#if choosing}
        <IconPicker bind:value={icon} auto={autoIcon} />
      {/if}
    </div>

    <div class="preview" role="status" aria-live="polite" class:dim={loading}>
      {#if previewFailed}
        <p class="muted">{m.theme_preview_failed()}</p>
      {:else if none}
        <p class="muted">{m.theme_preview_none()}</p>
      {:else if preview && q}
        <p class="count num">
          <b>{preview.name}</b>
          <span class="muted">{m.theme_preview_count({ tracks: String(preview.trackCount), artists: String(preview.artistCount) })}</span>
        </p>
        {#if preview.terms.length}
          <div class="chips">
            {#each preview.terms as t (t.label)}
              <span class="chip small">{t.label}</span>
            {/each}
          </div>
        {/if}
      {/if}
    </div>
  </form>
  {#snippet footer()}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <button type="button" class="btn btn-secondary" onclick={onclose}>{m.cancel()}</button>
    <button type="submit" form="theme-form" class="btn btn-primary" disabled={busy || !q || none}>{m.theme_create()}</button>
  {/snippet}
</Modal>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 0 14px;
    min-height: 32px;
    border: 0;
    border-radius: 16px;
    background: var(--fj-tint);
    color: var(--fj-text);
    font-size: 14px;
    font-weight: 600;
  }
  .chip.small {
    min-height: 26px;
    padding: 0 10px;
    font-size: 13px;
    background: var(--fj-alt-tint);
  }
  /* A tap target of 44px without a taller looking chip. */
  .pick {
    position: relative;
  }
  .pick::after {
    content: "";
    position: absolute;
    inset: -6px -2px;
  }
  .pick.on {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .icon-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
  }
  .tile {
    flex-shrink: 0;
    width: 44px;
    height: 44px;
    border-radius: 14px;
    background: var(--fj-bg);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  /* A fixed basis: where the button goes doesn't depend on the text. */
  .icon-text {
    flex: 1 1 130px;
    display: flex;
    flex-direction: column;
    font-size: 14px;
  }
  .icon-title {
    font-weight: 600;
  }
  /* The form is a column, which would squeeze an empty box. */
  [hidden] {
    display: none;
  }
  .preview {
    min-height: 64px;
    display: flex;
    flex-direction: column;
    gap: 10px;
    transition: opacity 0.15s;
  }
  .preview.dim {
    opacity: 0.55;
  }
  .preview p {
    margin: 0;
    font-size: 15px;
  }
  .count {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 8px;
  }
  .error {
    flex-basis: 100%;
    margin: 0;
    font-size: 14px;
  }
</style>
