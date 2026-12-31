<script lang="ts">
  // Quality profile editor: which formats are allowed, in which order, and
  // from which one on a download is good enough.
  import Select from "../ui/Select.svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type FormatInfo, type QualityProfile } from "../../lib/api";
  import { sizeLimitText, sizeStops } from "../../lib/downloads";
  import { fileSize } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";
  import Icon from "../ui/Icon.svelte";
  import Modal from "../ui/Modal.svelte";

  let {
    profile = null,
    formats,
    onclose,
    onsaved,
  }: {
    profile?: QualityProfile | null;
    formats: FormatInfo[];
    onclose: () => void;
    onsaved: () => void;
  } = $props();

  // The form starts from the profile it was opened for.
  // svelte-ignore state_referenced_locally
  const start = profile;
  let name = $state(start?.name ?? "");
  let allowed = $state<string[]>(start?.formats ? [...start.formats] : ["flac", "mp3_320"]);
  let cutoff = $state(start?.cutoff ?? "");
  let minSeeders = $state(String(start?.minSeeders ?? 1));
  let preferred = $state((start?.preferredWords ?? []).join(", "));
  let ignored = $state((start?.ignoredWords ?? []).join(", "));
  let upgrade = $state(start?.upgrade ?? false);
  let preferExplicit = $state(start?.preferExplicit ?? true);
  let maxSize = $state(start?.maxSizePercent ?? 100);
  let busy = $state(false);
  let error = $state("");

  const info = (code: string) => formats.find((f) => f.code === code);
  const label = (code: string) => info(code)?.label ?? code;
  const rest = $derived(formats.filter((f) => !allowed.includes(f.code)));
  // The cutoff has to stay one of the allowed formats.
  $effect(() => {
    if (cutoff && !allowed.includes(cutoff)) cutoff = "";
  });

  function move(i: number, by: -1 | 1) {
    const j = i + by;
    if (j < 0 || j >= allowed.length) return;
    const next = [...allowed];
    [next[i], next[j]] = [next[j], next[i]];
    allowed = next;
  }
  const remove = (code: string) => (allowed = allowed.filter((c) => c !== code));
  const add = (code: string) => (allowed = [...allowed, code]);
  // The slider works on the position in this list.
  const stops = sizeStops(start?.maxSizePercent ?? 100);
  const position = $derived(stops.indexOf(maxSize));
  const fraction = $derived(position / (stops.length - 1));
  const standard = stops.indexOf(100) / (stops.length - 1);
  const sizeText = $derived(
    !allowed.length ? "" : maxSize === 0 ? m.dl_profile_max_size_none() : sizeLimitText({ cutoff, formats: allowed, maxSizePercent: maxSize }, formats, prefs.locale),
  );
  const limits = $derived(
    allowed.map((code) => `${label(code)} ${fileSize(((info(code)?.maxAlbumBytes ?? 0) * maxSize) / 100, prefs.locale)}`).join(", "),
  );
  const words = (s: string) => s.split(",").map((w) => w.trim()).filter(Boolean);

  async function save(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = "";
    const body = {
      name: name.trim(),
      formats: allowed,
      cutoff,
      minSeeders: Number.parseInt(minSeeders, 10) || 0,
      preferredWords: words(preferred),
      ignoredWords: words(ignored),
      upgrade,
      preferExplicit,
      maxSizePercent: maxSize,
    };
    try {
      if (profile) await api.updateQualityProfile(profile.id, body);
      else await api.createQualityProfile(body);
      onsaved();
    } catch (err) {
      error = err instanceof ApiError && err.code === "name_taken" ? m.dl_err_name_taken() : err instanceof ApiError && err.status === 400 ? m.dl_err_invalid({ message: err.message }) : m.error_generic();
      busy = false;
    }
  }
</script>

<Modal title={profile ? m.dl_profile_dialog_edit({ name: profile.name }) : m.dl_profile_dialog_add()} {onclose} width={600}>
  <form id="profile-form" onsubmit={save}>
    <label>
      <span>{m.dl_profile_name()}</span>
      <input bind:value={name} required maxlength="60" autocomplete="off" />
    </label>

    <fieldset>
      <legend>{m.dl_profile_formats()}</legend>
      <p class="muted hint">{m.dl_profile_formats_hint()}</p>
      {#if allowed.length}
        <ol class="formats">
          {#each allowed as code, i (code)}
            <li>
              <span class="rank num" aria-hidden="true">{i + 1}</span>
              <span class="fname">{label(code)}</span>
              {#if info(code)?.lossless}<span class="tag">{m.dl_lossless()}</span>{/if}
              <span class="ctl">
                <button type="button" class="mini" aria-label={m.dl_profile_move_up({ name: label(code) })} disabled={i === 0} onclick={() => move(i, -1)}>
                  <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6 14l6-6 6 6" /></svg>
                </button>
                <button type="button" class="mini" aria-label={m.dl_profile_move_down({ name: label(code) })} disabled={i === allowed.length - 1} onclick={() => move(i, 1)}>
                  <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6 10l6 6 6-6" /></svg>
                </button>
                <button type="button" class="mini" aria-label={m.dl_profile_remove_format({ name: label(code) })} onclick={() => remove(code)}><Icon name="close" size={18} /></button>
              </span>
            </li>
          {/each}
        </ol>
      {/if}
      {#if rest.length}
        <div class="addrow">
          <span class="muted">{m.dl_profile_add_format()}</span>
          {#each rest as f (f.code)}
            <button type="button" class="chip-btn" onclick={() => add(f.code)}>+ {f.label}</button>
          {/each}
        </div>
      {/if}
    </fieldset>

    <label>
      <span>{m.dl_profile_cutoff()}</span>
      <Select
        bind:value={cutoff}
        label={m.dl_profile_cutoff()}
        options={[{ value: "", label: m.dl_profile_cutoff_none() }, ...allowed.map((code) => ({ value: code, label: label(code) }))]}
      />
      <small class="muted">{m.dl_profile_cutoff_hint()}</small>
    </label>
    <label>
      <span>{m.dl_profile_min_seeders()}</span>
      <input bind:value={minSeeders} type="number" inputmode="numeric" min="0" max="1000" step="1" />
    </label>
    <div class="size">
      <div class="size-head">
        <span>{m.dl_profile_max_size()}</span>
        <strong class="num">{sizeText}</strong>
      </div>
      <input
        class="fj-range"
        type="range"
        min="0"
        max={stops.length - 1}
        step="1"
        value={position}
        style:--p={`${fraction * 100}%`}
        aria-label={m.dl_profile_max_size()}
        aria-valuetext={sizeText || m.dl_profile_max_size()}
        oninput={(e) => (maxSize = stops[Number(e.currentTarget.value)])}
      />
      <div class="scale muted" aria-hidden="true">
        <span class="standard" style:--at={standard}>{m.dl_profile_max_size_standard()}</span>
        <span class="end">{m.dl_profile_max_size_none()}</span>
      </div>
      <!-- Both hints share one cell, so the dialog keeps its height while dragging. -->
      <div class="size-hints muted">
        <small class:off={maxSize !== 0}>{m.dl_profile_max_size_none_hint()}</small>
        {#if allowed.length}
          <small class:off={maxSize === 0}>{m.dl_profile_max_size_hint({ list: limits })}</small>
        {/if}
      </div>
    </div>
    <label>
      <span>{m.dl_profile_preferred()}</span>
      <input bind:value={preferred} autocomplete="off" spellcheck="false" placeholder="remastered, cd" />
      <small class="muted">{m.dl_profile_preferred_hint()}</small>
    </label>
    <label>
      <span>{m.dl_profile_ignored()}</span>
      <input bind:value={ignored} autocomplete="off" spellcheck="false" placeholder="upsampled, mqa" />
      <small class="muted">{m.dl_profile_ignored_hint()}</small>
    </label>
    <label class="check">
      <input type="checkbox" bind:checked={upgrade} />
      <span>
        {m.dl_profile_upgrade()}
        <small class="muted">{m.dl_profile_upgrade_hint()}</small>
      </span>
    </label>
    <label class="check">
      <input type="checkbox" bind:checked={preferExplicit} />
      <span>
        {m.dl_profile_explicit()}
        <small class="muted">{m.dl_profile_explicit_hint()}</small>
      </span>
    </label>
    {#if error}<p class="note" role="alert">{error}</p>{/if}
  </form>
  {#snippet footer()}
    <button type="button" class="btn btn-secondary" onclick={onclose}>{m.cancel()}</button>
    <button type="submit" form="profile-form" class="btn btn-primary" disabled={busy || !allowed.length}>{m.save()}</button>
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
  .check {
    flex-direction: row;
    align-items: flex-start;
    gap: 12px;
    min-height: 44px;
  }
  .check input {
    width: 20px;
    height: 20px;
    margin-top: 2px;
    accent-color: var(--fj-text);
    flex-shrink: 0;
  }
  .check span {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  small {
    font-weight: 400;
    font-size: 13px;
  }
  .size {
    display: flex;
    flex-direction: column;
    font-size: 14px;
  }
  .size-head {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 12px;
    font-weight: 600;
  }
  .size-head strong {
    font-weight: 700;
    text-align: right;
  }
  /* A touch target of 44px; the thumb doesn't wait for a hover. */
  .size input {
    width: 100%;
    height: 44px;
    flex: none;
  }
  /* The focus ring goes around the thumb: around the whole input it would cross the texts. */
  .size input:focus-visible {
    outline: none;
  }
  .size input:focus-visible::-webkit-slider-thumb {
    box-shadow: 0 0 0 3px var(--fj-surface), 0 0 0 5px var(--fj-text);
  }
  .size input:focus-visible::-moz-range-thumb {
    box-shadow: 0 0 0 3px var(--fj-surface), 0 0 0 5px var(--fj-text);
  }
  .size input::-webkit-slider-thumb {
    opacity: 1;
  }
  .size input::-moz-range-thumb {
    opacity: 1;
  }
  .scale {
    position: relative;
    height: 26px;
    margin-top: -10px;
    font-size: 12px;
  }
  .scale span {
    position: absolute;
    top: 8px;
    white-space: nowrap;
  }
  /* Under the thumb's centre, which travels from 7px to 7px before the end. */
  .standard {
    left: calc(7px + var(--at) * (100% - 14px));
    transform: translateX(-50%);
  }
  .standard::before {
    content: "";
    position: absolute;
    left: 50%;
    bottom: 100%;
    width: 1px;
    height: 6px;
    background: currentColor;
  }
  .end {
    right: 0;
  }
  .size-hints {
    display: grid;
    margin-top: 6px;
  }
  .size-hints small {
    grid-area: 1 / 1;
  }
  .off {
    visibility: hidden;
  }
  fieldset {
    border: 0;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  legend {
    font-weight: 600;
    font-size: 14px;
    padding: 0;
    margin-bottom: 4px;
  }
  .hint {
    margin: 0;
    font-size: 13px;
  }
  .formats {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .formats li {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 48px;
    padding: 2px 6px 2px 12px;
    border-radius: 14px;
    background: var(--fj-bg);
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .rank {
    width: 22px;
    height: 22px;
    border-radius: 11px;
    background: var(--fj-tint);
    font-size: 12px;
    font-weight: 700;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }
  .fname {
    font-weight: 600;
    font-size: 15px;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .tag {
    font-size: 12px;
    font-weight: 600;
    color: var(--fj-muted);
    box-shadow: inset 0 0 0 1px var(--fj-line);
    border-radius: 10px;
    padding: 1px 8px;
    flex-shrink: 0;
  }
  .ctl {
    margin-left: auto;
    display: flex;
    flex-shrink: 0;
  }
  .mini {
    width: 40px;
    height: 44px;
    border: 0;
    background: transparent;
    border-radius: 12px;
    color: var(--fj-text);
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .mini:hover:not(:disabled) {
    background: var(--fj-tint);
  }
  .mini:disabled {
    opacity: 0.3;
    cursor: default;
  }
  .addrow {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    font-size: 14px;
  }
  .chip-btn {
    min-height: 36px;
    padding: 0 14px;
    border: 0;
    border-radius: 18px;
    background: transparent;
    box-shadow: inset 0 0 0 1px var(--fj-line);
    font-size: 14px;
    font-weight: 600;
  }
  .chip-btn:hover {
    background: var(--fj-tint);
  }
  .note {
    margin: 0;
    background: var(--fj-alt-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
</style>
