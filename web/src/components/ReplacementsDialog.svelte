<script lang="ts">
  // Edits the replacement characters for file names (the Windows table). Saves on its own.
  import { m } from "../lib/paraglide/messages.js";
  import { ApiError, type Replacements } from "../lib/api";
  import Icon from "./Icon.svelte";
  import Modal from "./Modal.svelte";

  let {
    value,
    defaults,
    onclose,
    onsave,
  }: {
    /** The saved table. */
    value: Replacements;
    defaults: Replacements;
    onclose: () => void;
    onsave: (r: Replacements) => Promise<void>;
  } = $props();

  const copy = (r: Replacements): Replacements => ({ windows: r.windows, table: r.table.map((x) => ({ ...x })) });
  // svelte-ignore state_referenced_locally
  let draft = $state<Replacements>(copy(value));
  let busy = $state(false);
  let error = $state("");

  const dirty = $derived(JSON.stringify($state.snapshot(draft)) !== JSON.stringify(value));

  const codepoints = (t: string) =>
    [...t].map((c) => "U+" + c.codePointAt(0)!.toString(16).toUpperCase().padStart(4, "0")).join(" ");
  const add = () => (draft.table = [...draft.table, { from: "", to: "" }]);
  const drop = (i: number) => (draft.table = draft.table.filter((_, j) => j !== i));
  const reset = () => (draft = copy(defaults));

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!dirty || busy) return;
    busy = true;
    error = "";
    try {
      await onsave($state.snapshot(draft));
    } catch (err) {
      error = err instanceof ApiError && err.status === 400 ? m.dl_err_invalid({ message: err.message }) : m.error_generic();
      busy = false;
    }
  }
</script>

<Modal title={m.imp_repl_title()} width={560} {onclose}>
  <form id="repl-form" onsubmit={submit}>
    <p class="muted small">{m.imp_repl_hint()}</p>
    <label class="check">
      <input type="checkbox" bind:checked={draft.windows} />
      <span>
        {m.imp_repl_windows()}
        <small class="muted">{m.imp_repl_windows_hint()}</small>
      </span>
    </label>
    <div class="rows" class:off={!draft.windows}>
      <div class="rowhead" aria-hidden="true"><span>{m.imp_repl_from()}</span><span>{m.imp_repl_to()}</span><span></span><span></span></div>
      {#each draft.table as row, i (i)}
        <div class="rrow">
          <input class="mono ch" bind:value={row.from} maxlength="2" aria-label={m.imp_repl_from()} autocomplete="off" spellcheck="false" />
          <input class="mono ch" bind:value={row.to} maxlength="8" aria-label={m.imp_repl_to()} autocomplete="off" spellcheck="false" />
          <button type="button" class="icon-btn" aria-label={m.imp_repl_remove({ char: row.from || "?" })} onclick={() => drop(i)}><Icon name="close" /></button>
          <span class="muted small mono cp">{codepoints(row.from)}{row.to ? " → " + codepoints(row.to) : ""}</span>
        </div>
      {/each}
    </div>
    <div class="row">
      <button type="button" class="btn btn-quiet" onclick={add}>{m.imp_repl_add()}</button>
      <button type="button" class="btn btn-quiet" onclick={reset}>{m.imp_repl_reset()}</button>
    </div>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
  </form>
  {#snippet footer()}
    <button type="button" class="btn btn-secondary" onclick={onclose}>{m.cancel()}</button>
    <button type="submit" form="repl-form" class="btn btn-primary" disabled={!dirty || busy}>{m.save()}</button>
  {/snippet}
</Modal>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  p {
    margin: 0;
  }
  small,
  .small {
    font-weight: 400;
    font-size: 13px;
  }
  .error {
    font-size: 14px;
    font-weight: 600;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  .mono {
    font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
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
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
    padding: 0 14px;
    min-height: 36px;
    height: 36px;
    font-size: 14px;
  }
  .btn-quiet:hover:not(:disabled) {
    background: var(--fj-bg);
  }
  .rrow input {
    min-height: 44px;
    padding: 0 12px;
    border-radius: 12px;
    border: 0;
    background: var(--fj-bg);
    box-shadow: inset 0 0 0 1px var(--fj-line);
    color: var(--fj-text);
    min-width: 0;
  }
  .rows {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .rows.off {
    opacity: 0.45;
  }
  .rowhead,
  .rrow {
    display: grid;
    grid-template-columns: 90px minmax(0, 160px) 44px minmax(0, 1fr);
    gap: 8px;
    align-items: center;
  }
  .rowhead {
    font-size: 13px;
    color: var(--fj-muted);
  }
  .ch {
    text-align: center;
    font-size: 17px;
  }
  .icon-btn {
    width: 44px;
    height: 44px;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-muted);
    display: inline-grid;
    place-items: center;
  }
  .icon-btn:hover {
    background: var(--fj-bg);
    color: var(--fj-text);
  }
  @media (max-width: 720px) {
    .rowhead,
    .rrow {
      grid-template-columns: 72px minmax(0, 1fr) 44px;
    }
    .cp {
      display: none;
    }
  }
</style>
