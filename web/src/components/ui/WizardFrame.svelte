<script lang="ts">
  // The frame of the step by step guides: a dialog with the step count, progress dots and the step's
  // heading. It also styles what both guides put into a step (text, numbered list, hint, error).
  import type { Snippet } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import Modal from "./Modal.svelte";

  let {
    title,
    step,
    total,
    heading = "",
    onclose,
    locked = false,
    children,
    footer,
  }: {
    title: string;
    /** 0 while there is no step to show yet; a step after `total` has no dots. */
    step: number;
    total: number;
    heading?: string;
    onclose: () => void;
    /** It can't be closed by the person (Modal). */
    locked?: boolean;
    children: Snippet;
    footer: Snippet;
  } = $props();

  const counted = $derived(step >= 1 && step <= total);
</script>

<Modal {title} subtitle={counted ? m.sp_w_step({ n: String(step), total: String(total) }) : ""} width={520} {onclose} {locked} {footer}>
  <!-- No box of its own, so the parts stay items of the dialog body; it only scopes the styles. -->
  <div class="wizard">
    {#if counted}
      <div class="progress" aria-hidden="true">
        <span class="dots">
          {#each Array.from({ length: total }, (_, i) => i + 1) as n (n)}<span class="dot" class:on={n <= step}></span>{/each}
        </span>
      </div>
    {/if}
    {#if heading}<h3>{heading}</h3>{/if}
    {@render children()}
  </div>
</Modal>

<style>
  .wizard {
    display: contents;
  }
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
  .wizard :global(.text),
  .wizard :global(.note) {
    margin: 0;
    line-height: 1.45;
  }
  .wizard :global(.note) {
    font-size: 13.5px;
  }
  .wizard :global(.steps) {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .wizard :global(.steps li) {
    display: flex;
    gap: 12px;
    align-items: flex-start;
    line-height: 1.45;
  }
  .wizard :global(.n) {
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
  .wizard :global(.open) {
    align-self: flex-start;
    text-decoration: none;
  }
  .wizard :global(.expect) {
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
  .wizard :global(.expect svg) {
    flex-shrink: 0;
    margin-top: 1px;
  }
  .wizard :global(.error) {
    margin: 0;
    padding: 10px 14px;
    border-radius: 14px;
    background: var(--fj-tint);
    font-size: 14px;
    font-weight: 600;
    line-height: 1.4;
  }
</style>
