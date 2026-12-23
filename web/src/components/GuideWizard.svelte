<script module lang="ts">
  export interface Step {
    title: string;
    /** Intro line of the step. */
    text?: string;
    /** Numbered sub-steps. */
    items?: string[];
    /** A link that opens in a new tab. */
    link?: { href: string; label: string };
    /** A quiet hint below, for what to expect or what may be named differently. */
    hint?: string;
  }
</script>

<script lang="ts">
  // A short step by step guide for something that has to be done outside Fjolka (look up an address at
  // Deezer, export a Google Takeout). Same look as the Spotify guide. The last step can ask for what the
  // guide was about: an address to paste, or a file to upload; `onsubmit` returns an error text or null.
  // Without `field` the guide is only steps, and the last one closes it.
  import { m } from "../lib/paraglide/messages.js";
  import Icon from "./Icon.svelte";
  import Modal from "./Modal.svelte";

  let {
    title,
    steps,
    field,
    onsubmit,
    onclose,
  }: {
    title: string;
    steps: Step[];
    /** The last step also asks for this. */
    field?: { kind: "text" | "file"; label: string; placeholder?: string; accept?: string; submit: string; busy: string; hint?: string };
    onsubmit?: (value: string | File) => Promise<string | null>;
    onclose: () => void;
  } = $props();

  // One step more than the guide has: the last is the input.
  const total = $derived(steps.length + (field ? 1 : 0));
  let step = $state(1);
  let text = $state("");
  let file = $state<File | null>(null);
  let fileInput = $state<HTMLInputElement>();
  let busy = $state(false);
  let error = $state("");

  const current = $derived(step <= steps.length ? steps[step - 1] : null);
  const last = $derived(step === total);
  const ready = $derived(field?.kind === "text" ? !!text.trim() : !!file);

  async function submit(e?: SubmitEvent) {
    e?.preventDefault();
    if (!field || !onsubmit || !ready || busy) return;
    busy = true;
    error = "";
    const err = await onsubmit(field.kind === "text" ? text.trim() : file!);
    busy = false;
    if (err) error = err;
  }
</script>

{#snippet rich(str: string)}
  <!-- `code` between backticks; plain split, no {@html}. A code run breaks only between its words. -->
  {#each str.split("`") as part, i (i)}
    {#if i % 2 === 1}<code>{#each part.split(" ") as word, j (j)}{#if j > 0}{" "}{/if}<span class="w">{word}</span>{/each}</code>{:else}{part}{/if}
  {/each}
{/snippet}

<Modal {title} subtitle={m.sp_w_step({ n: String(step), total: String(total) })} width={520} {onclose}>
  <div class="progress" aria-hidden="true">
    <span class="dots">
      {#each Array.from({ length: total }, (_, i) => i + 1) as n (n)}<span class="dot" class:on={n <= step}></span>{/each}
    </span>
  </div>
  {#if current}
    <h3>{current.title}</h3>
    {#if current.text}<p class="text">{@render rich(current.text)}</p>{/if}
    {#if current.link}
      <a class="btn btn-secondary open" href={current.link.href} target="_blank" rel="noopener noreferrer">
        <Icon name="external" size={18} />{current.link.label}
      </a>
    {/if}
    {#if current.items}
      <ol class="steps">
        {#each current.items as item, i (i)}
          <li><span class="n num" aria-hidden="true">{i + 1}</span><span>{@render rich(item)}</span></li>
        {/each}
      </ol>
    {/if}
    {#if current.hint}
      <p class="expect"><Icon name="clock" size={20} /><span>{@render rich(current.hint)}</span></p>
    {/if}
  {:else if field}
    <h3>{field.label}</h3>
    <form id="guide-form" onsubmit={submit}>
      {#if field.kind === "text"}
        <!-- svelte-ignore a11y_autofocus (the step asks for exactly this one thing) -->
        <input
          bind:value={text}
          type="text"
          inputmode="url"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          autofocus
          placeholder={field.placeholder}
          aria-label={field.label}
          aria-invalid={error ? "true" : undefined}
        />
      {:else}
        <div class="filebox">
          <button type="button" class="btn btn-secondary" onclick={() => fileInput?.click()}><Icon name="upload" size={16} />{file ? file.name : field.placeholder}</button>
          <input
            bind:this={fileInput}
            class="visually-hidden"
            type="file"
            accept={field.accept}
            tabindex="-1"
            aria-hidden="true"
            onchange={(e) => (file = e.currentTarget.files?.[0] ?? null)}
          />
        </div>
      {/if}
      {#if field.hint}<p class="muted note">{field.hint}</p>{/if}
    </form>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
  {/if}
  {#snippet footer()}
    {#if step === 1}
      <button type="button" class="btn btn-secondary" onclick={onclose}>{m.cancel()}</button>
    {:else}
      <button type="button" class="btn btn-secondary" disabled={busy} onclick={() => (step -= 1)}>{m.sp_w_back()}</button>
    {/if}
    {#if current && !(last && !field)}
      <button type="button" class="btn btn-primary" onclick={() => (step += 1)}>{m.next()}</button>
    {:else if current}
      <button type="button" class="btn btn-primary" onclick={onclose}>{m.sp_w_done()}</button>
    {:else if field}
      <button type="submit" form="guide-form" class="btn btn-primary" disabled={!ready || busy}>{busy ? field.busy : field.submit}</button>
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
    min-height: 26px;
    align-items: center;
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
  }
  .steps {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .steps li {
    display: flex;
    gap: 12px;
    align-items: flex-start;
    line-height: 1.45;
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
  form {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .filebox .btn {
    max-width: 100%;
    overflow-wrap: anywhere;
    height: auto;
    min-height: 44px;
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
  code {
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 0.9em;
    padding: 1px 5px;
    background: var(--fj-tint);
    border-radius: 0;
    -webkit-box-decoration-break: clone;
    box-decoration-break: clone;
  }
  code .w {
    white-space: nowrap;
  }
  .error {
    margin: 0;
    padding: 10px 14px;
    border-radius: 14px;
    background: var(--fj-tint);
    font-size: 14px;
    font-weight: 600;
    line-height: 1.4;
  }
</style>
