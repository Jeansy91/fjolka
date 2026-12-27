<script lang="ts">
  // Administration → Downloads → Import (admin): how finished downloads go into the library.
  import { tick } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type ImportCover, type ImportInfo, type ImportMode, type Replacements, type TemplatePreview } from "../../lib/api";
  import Icon from "../ui/Icon.svelte";
  import ReplacementsDialog from "./ReplacementsDialog.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { insertText } from "../../lib/insertText";

  let info = $state<ImportInfo | null>(null);
  let modeTorrent = $state<ImportMode>("copy");
  let modeUsenet = $state<ImportMode>("move");
  let template = $state("");
  let removeFromClient = $state(false);
  let clearHistory = $state(false);
  let deleteIncomplete = $state(true);
  let cover = $state<ImportCover>("folder");
  let tagRemove = $state<string[]>([]);
  let tagUnknown = $state(true);
  let repl = $state<Replacements>({ windows: true, table: [] });
  let newTag = $state("");
  let preview = $state<TemplatePreview | null>(null);
  let busy = $state(false);
  let msg = $state("");
  let replOpen = $state(false);

  function apply(i: ImportInfo) {
    info = i;
    modeTorrent = i.modeTorrent;
    modeUsenet = i.modeUsenet;
    template = i.template;
    removeFromClient = i.removeFromClient;
    clearHistory = i.clearHistory;
    deleteIncomplete = i.deleteIncomplete;
    cover = i.cover;
    tagRemove = [...i.tagRemove];
    tagUnknown = i.tagRemoveUnknown;
    repl = { windows: i.replacements.windows, table: i.replacements.table.map((r) => ({ ...r })) };
  }
  const dirty = $derived(
    !!info &&
      (modeTorrent !== info.modeTorrent ||
        modeUsenet !== info.modeUsenet ||
        template.trim() !== info.template ||
        removeFromClient !== info.removeFromClient ||
        clearHistory !== info.clearHistory ||
        deleteIncomplete !== info.deleteIncomplete ||
        cover !== info.cover ||
        tagUnknown !== info.tagRemoveUnknown ||
        JSON.stringify(tagRemove) !== JSON.stringify(info.tagRemove) ||
        JSON.stringify(repl) !== JSON.stringify(info.replacements)),
  );

  $effect(() => {
    api.importSettings().then(apply).catch(() => (msg = m.error_generic()));
  });

  // The preview follows the template and the replacement table while typing.
  $effect(() => {
    const text = template;
    const table = $state.snapshot(repl);
    if (!info) return;
    const ctrl = new AbortController();
    const timer = setTimeout(() => {
      api
        .previewImportTemplate(text, table, ctrl.signal)
        .then((p) => (preview = p))
        .catch(() => {});
    }, 200);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  });

  async function save(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    msg = "";
    try {
      apply(await api.setImportSettings({ modeTorrent, modeUsenet, template: template.trim(), removeFromClient, clearHistory, deleteIncomplete, cover, tagRemove, tagRemoveUnknown: tagUnknown, replacements: $state.snapshot(repl) }));
      toast.show(m.saved());
    } catch (err) {
      msg = err instanceof ApiError && err.status === 400 ? m.dl_err_invalid({ message: err.message }) : m.error_generic();
    } finally {
      busy = false;
    }
  }

  // The dialog saves on its own: only the table changes, other unsaved edits of the form stay as they are.
  async function saveRepl(r: Replacements) {
    if (!info) return;
    const i = info;
    const saved = await api.setImportSettings({
      modeTorrent: i.modeTorrent,
      modeUsenet: i.modeUsenet,
      template: i.template,
      removeFromClient: i.removeFromClient,
      clearHistory: i.clearHistory,
      deleteIncomplete: i.deleteIncomplete,
      cover: i.cover,
      tagRemove: [...i.tagRemove],
      tagRemoveUnknown: i.tagRemoveUnknown,
      replacements: r,
    });
    info = saved;
    repl = { windows: saved.replacements.windows, table: saved.replacements.table.map((x) => ({ ...x })) };
    toast.show(m.saved());
    replOpen = false;
  }

  const modes: ImportMode[] = ["copy", "move", "hardlink"];
  const modeLabel: Record<ImportMode, () => string> = {
    copy: () => m.imp_mode_copy(),
    move: () => m.imp_mode_move(),
    hardlink: () => m.imp_mode_hardlink(),
  };
  const covers: ImportCover[] = ["folder", "embedded", "both"];
  const coverLabel: Record<ImportCover, () => string> = {
    folder: () => m.imp_cover_folder(),
    embedded: () => m.imp_cover_embedded(),
    both: () => m.imp_cover_both(),
  };
  const lib = $derived(info?.library);
  // Insert a placeholder at the cursor; before the extension while the field has not been used.
  let templateInput: HTMLInputElement;
  let templateTouched = false;
  async function add(token: string) {
    const { selectionStart, selectionEnd } = templateInput;
    const range = templateTouched ? { start: selectionStart ?? template.length, end: selectionEnd ?? template.length } : undefined;
    const next = insertText(template, token, range);
    template = next.text;
    await tick();
    templateInput.focus();
    templateInput.setSelectionRange(next.caret, next.caret);
  }
  function useDefaultTemplate() {
    template = info!.defaultTemplate;
    templateTouched = false;
  }
  const tokenOf = (p: string) => (p === "track" ? "{track:02}" : `{${p}}`);

  // The removal list.
  function addTags() {
    const known = new Set(tagRemove.map((t) => t.toUpperCase()));
    const fresh: string[] = [];
    for (const raw of newTag.split(/[\n,]/)) {
      const t = raw.trim();
      if (t && !known.has(t.toUpperCase())) {
        known.add(t.toUpperCase());
        fresh.push(t);
      }
    }
    tagRemove = [...fresh, ...tagRemove];
    newTag = "";
  }
  const dropTag = (t: string) => (tagRemove = tagRemove.filter((x) => x !== t));
  const resetTags = () => info && ((tagRemove = [...info.defaultTagRemove]), (tagUnknown = true));
</script>

<section class="card">
  <div class="head">
    <div>
      <h2>{m.imp_title()}</h2>
      <p class="muted">{m.imp_hint()}</p>
    </div>
  </div>

  {#if lib}
    <div class="lib" class:bad={lib.status !== "ok"} role="status">
      <strong>{m.imp_library()}</strong>
      <span>
        {#if lib.status === "ok"}{m.imp_library_ok({ path: lib.path })}
        {:else if lib.status === "not_writable"}{m.imp_library_not_writable({ path: lib.path })}
        {:else if lib.status === "not_found"}{m.imp_library_not_found({ path: lib.path })}
        {:else}{m.imp_library_not_set()}{/if}
      </span>
    </div>
  {/if}

  {#if info}
    <div class="lib" class:bad={info.downloads.status !== "ok"} role="status">
      <strong>{m.imp_downloads()}</strong>
      <span>
        {#if info.downloads.status === "ok"}{m.imp_downloads_ok({ paths: info.downloads.paths.join(", ") })}
        {:else if info.downloads.status === "not_found"}{m.imp_downloads_not_found({ paths: info.downloads.paths.join(", ") })}
        {:else}{m.imp_downloads_not_set()}{/if}
      </span>
    </div>
  {/if}

  <form onsubmit={save}>
    {#each [["torrent", m.imp_mode_torrent()], ["usenet", m.imp_mode_usenet()]] as [kind, label] (kind)}
      <fieldset>
        <legend>{label}</legend>
        <div class="choices">
          {#each modes as mode (mode)}
            <button
              type="button"
              class="choice"
              aria-pressed={(kind === "torrent" ? modeTorrent : modeUsenet) === mode}
              onclick={() => (kind === "torrent" ? (modeTorrent = mode) : (modeUsenet = mode))}>{modeLabel[mode]()}</button
            >
          {/each}
        </div>
      </fieldset>
    {/each}
    <p class="muted small">{m.imp_mode_hint()}</p>

    <label>
      <span>{m.imp_template()}</span>
      <input class="mono" bind:this={templateInput} bind:value={template} onfocus={() => (templateTouched = true)} maxlength="300" autocomplete="off" spellcheck="false" aria-invalid={preview?.ok === false} />
      <small class="muted">{m.imp_template_hint()}</small>
    </label>
    {#if info}
      <div class="holders" aria-label={m.imp_placeholders()}>
        {#each info.placeholders as p (p)}
          <button type="button" class="holder" onclick={() => add(tokenOf(p))}>{tokenOf(p)}</button>
        {/each}
        <button type="button" class="btn btn-quiet" disabled={template === info.defaultTemplate} onclick={useDefaultTemplate}>{m.imp_template_default()}</button>
      </div>
    {/if}
    {#if preview}
      <div class="preview" class:bad={!preview.ok} role="status">
        {#if preview.ok}
          <span class="label">{m.imp_preview()}</span>
          <dl>
            <dt>{m.imp_preview_single()}</dt>
            <dd class="mono">{preview.single}</dd>
            <dt>{m.imp_preview_reissue()}</dt>
            <dd class="mono">{preview.reissue}</dd>
            <dt>{m.imp_preview_multi()}</dt>
            <dd class="mono">{preview.multi}</dd>
            <dt>{m.imp_preview_many()}</dt>
            <dd class="mono">{preview.many}</dd>
            <dt>{m.imp_preview_special()}</dt>
            <dd class="mono">{preview.special}</dd>
          </dl>
        {:else}
          <span>{m.imp_template_invalid({ message: preview.error ?? "" })}</span>
        {/if}
      </div>
    {/if}

    <div class="repl" role="group" aria-label={m.imp_repl_title()}>
      <div class="repl-text">
        <span class="label">{m.imp_repl_title()}</span>
        <span class="repl-status">{repl.windows ? m.imp_repl_summary_on({ n: repl.table.length }) : m.imp_repl_summary_off()}</span>
        {#if repl.windows && repl.table.length}
          <span class="repl-map mono" aria-hidden="true">
            {#each repl.table as r, i (i)}<span class="pair">{r.from}<span class="arrow">→</span>{r.to || "∅"}</span>{/each}
          </span>
        {/if}
      </div>
      <button type="button" class="btn btn-secondary" disabled={!info} onclick={() => (replOpen = true)}>{m.imp_repl_edit()}</button>
    </div>

    <fieldset>
      <legend>{m.imp_cover()}</legend>
      <div class="choices">
        {#each covers as c (c)}
          <button type="button" class="choice" aria-pressed={cover === c} onclick={() => (cover = c)}>{coverLabel[c]()}</button>
        {/each}
      </div>
    </fieldset>
    <p class="muted small">{m.imp_cover_hint()}</p>

    <fieldset class="tags">
      <legend>{m.imp_tags_title()}</legend>
      <p class="muted small">{m.imp_tags_hint()}</p>
      <div class="addrow">
        <input
          class="mono"
          bind:value={newTag}
          placeholder={m.imp_tags_add()}
          aria-label={m.imp_tags_add()}
          maxlength="64"
          autocomplete="off"
          spellcheck="false"
          onkeydown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              addTags();
            }
          }}
        />
        <button type="button" class="btn btn-secondary" disabled={!newTag.trim()} onclick={addTags}>{m.imp_tags_add_btn()}</button>
      </div>
      <ul class="chips" aria-label={m.imp_tags_title()}>
        {#each tagRemove as t (t)}
          <li class="chip mono">
            <span>{t}</span>
            <button type="button" aria-label={m.imp_tags_remove({ tag: t })} onclick={() => dropTag(t)}><Icon name="close" /></button>
          </li>
        {/each}
      </ul>
      <div class="row">
        <span class="muted small num">{m.imp_tags_count({ n: tagRemove.length })}</span>
        <button type="button" class="btn btn-quiet" disabled={!info || (JSON.stringify(tagRemove) === JSON.stringify(info.defaultTagRemove) && tagUnknown)} onclick={resetTags}>{m.imp_tags_reset()}</button>
      </div>
      <label class="check">
        <input type="checkbox" bind:checked={tagUnknown} />
        <span>
          {m.imp_tags_unknown()}
          <small class="muted">{m.imp_tags_unknown_hint()}</small>
        </span>
      </label>
      {#if info}<p class="muted small protected">{m.imp_tags_protected({ tags: info.protectedTags.join(", ") })}</p>{/if}
    </fieldset>

    <div class="notes">
      <span class="label">{m.imp_notes_title()}</span>
      <ul>
        <li>{m.imp_note_tags()}</li>
        <li>{m.imp_note_containers()}</li>
        <li>{m.imp_note_lyrics()}</li>
      </ul>
    </div>

    <label class="check">
      <input type="checkbox" bind:checked={removeFromClient} />
      <span>
        {m.imp_remove()}
        <small class="muted">{m.imp_remove_hint()}</small>
      </span>
    </label>

    <label class="check">
      <input type="checkbox" bind:checked={clearHistory} />
      <span>
        {m.imp_clear_history()}
        <small class="muted">{m.imp_clear_history_hint()}</small>
      </span>
    </label>

    <label class="check">
      <input type="checkbox" bind:checked={deleteIncomplete} />
      <span>
        {m.imp_delete_incomplete()}
        <small class="muted">{m.imp_delete_incomplete_hint()}</small>
      </span>
    </label>

    <div class="row">
      <button type="submit" class="btn btn-secondary" disabled={!dirty || busy || preview?.ok === false}>{m.save()}</button>
      {#if msg}<span class="muted" role="status">{msg}</span>{/if}
    </div>
  </form>
</section>

{#if replOpen && info}
  <ReplacementsDialog value={info.replacements} defaults={info.defaultReplacements} onclose={() => (replOpen = false)} onsave={saveRepl} />
{/if}

<style>
  section {
    padding: 28px 32px;
    display: flex;
    flex-direction: column;
    gap: 20px;
  }
  h2 {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  p {
    margin: 0;
  }
  .head p {
    margin-top: 4px;
    max-width: 62ch;
  }
  form {
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  small,
  .small {
    font-weight: 400;
    font-size: 13px;
  }
  .small {
    max-width: 70ch;
  }
  fieldset {
    border: 0;
    margin: 0;
    padding: 0;
  }
  legend {
    font-weight: 600;
    font-size: 14px;
    padding: 0;
    margin-bottom: 8px;
  }
  .choices {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .choice {
    min-height: 44px;
    padding: 0 18px;
    border-radius: 22px;
    border: 0;
    background: var(--fj-bg);
    box-shadow: 0 0 0 1px var(--fj-line);
    font-size: 15px;
  }
  .choice[aria-pressed="true"] {
    box-shadow: 0 0 0 2px var(--fj-text);
    font-weight: 600;
  }
  .notes {
    background: var(--fj-bg);
    border-radius: 16px;
    padding: 14px 18px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .notes .label {
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
  }
  .notes ul {
    margin: 0;
    padding-left: 18px;
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 14px;
    max-width: 70ch;
  }
  .mono {
    font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
    font-size: 14px;
  }
  .holders {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 8px;
    margin-top: -6px;
  }
  .holder {
    min-height: 32px;
    padding: 0 10px;
    border-radius: 16px;
    border: 0;
    background: var(--fj-tint);
    font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
    font-size: 13px;
  }
  .lib {
    display: flex;
    flex-direction: column;
    gap: 2px;
    background: var(--fj-tint);
    padding: 12px 16px;
    border-radius: 14px;
    font-size: 14px;
    overflow-wrap: anywhere;
  }
  .lib.bad,
  .preview.bad {
    background: var(--fj-alt-tint);
  }
  .preview {
    background: var(--fj-bg);
    box-shadow: inset 0 0 0 1px var(--fj-line);
    border-radius: 14px;
    padding: 12px 16px;
    font-size: 14px;
  }
  .preview .label {
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
  }
  .preview.bad {
    box-shadow: none;
    font-weight: 600;
  }
  dl {
    margin: 6px 0 0;
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 6px 16px;
    align-items: baseline;
  }
  dt {
    color: var(--fj-muted);
    font-size: 13px;
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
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
  fieldset.tags {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  fieldset.tags legend {
    margin-bottom: 0;
  }
  .addrow input {
    min-height: 44px;
    padding: 0 12px;
    border-radius: 12px;
    border: 0;
    background: var(--fj-bg);
    box-shadow: inset 0 0 0 1px var(--fj-line);
    color: var(--fj-text);
    min-width: 0;
  }
  .repl {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    background: var(--fj-bg);
    border-radius: 16px;
    padding: 14px 18px;
  }
  .repl-text {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .repl-text .label {
    font-size: 14px;
    font-weight: 600;
  }
  .repl-status {
    font-size: 14px;
    color: var(--fj-muted);
  }
  .repl-map {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 4px;
  }
  .pair {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-height: 28px;
    padding: 0 10px;
    border-radius: 14px;
    background: var(--fj-tint);
    font-size: 14px;
    max-width: 100%;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .arrow {
    color: var(--fj-muted);
    font-size: 12px;
  }
  .repl .btn {
    min-height: 44px;
    flex-shrink: 0;
  }
  .addrow {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .addrow input {
    flex: 1;
  }
  .chips {
    list-style: none;
    margin: 0;
    padding: 12px;
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    max-height: 220px;
    overflow-y: auto;
    border-radius: 14px;
    background: var(--fj-bg);
    box-shadow: inset 0 0 0 1px var(--fj-line);
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    background: var(--fj-tint);
    border-radius: 16px;
    padding: 0 4px 0 12px;
    min-height: 32px;
    font-size: 13px;
  }
  .chip button {
    width: 28px;
    height: 28px;
    border: 0;
    border-radius: 14px;
    background: transparent;
    color: var(--fj-muted);
    display: inline-grid;
    place-items: center;
  }
  .chip button:hover {
    background: var(--fj-bg);
    color: var(--fj-text);
  }
  .chip :global(svg) {
    width: 14px;
    height: 14px;
  }
  .protected {
    overflow-wrap: anywhere;
  }
  @media (max-width: 720px) {
    .repl {
      flex-direction: column;
      align-items: stretch;
    }
    section {
      padding: 22px 18px;
    }
    dl {
      grid-template-columns: minmax(0, 1fr);
      gap: 0;
    }
    dd {
      margin-bottom: 8px;
    }
  }
</style>
