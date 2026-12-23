<script lang="ts">
  // The line under the title of an imported playlist: where it comes from, how many of its songs are
  // here, and while Fjolka is still matching the others a quiet progress state.
  import { m } from "../../lib/paraglide/messages.js";
  import type { PlaylistImport } from "../../lib/api";
  import { prefs } from "../../lib/prefs.svelte";
  import Icon from "../ui/Icon.svelte";

  let { imp }: { imp: PlaylistImport } = $props();

  const c = $derived(imp.counts);
  const done = $derived(imp.total > 0 ? Math.round(((imp.total - c.pending) / imp.total) * 100) : 100);
  const when = $derived(
    imp.lastSyncedAt ? new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }).format(new Date(imp.lastSyncedAt)) : "",
  );
</script>

<div class="source">
  <p class="line num">
    {#if imp.sourceUrl}
      <a class="from" href={imp.sourceUrl} target="_blank" rel="noopener noreferrer" title={m.pimport_open_source({ provider: imp.providerName })}>
        {m.pimport_from({ provider: imp.providerName })}<Icon name="external" size={14} />
      </a>
    {:else}
      <span class="from">{imp.provider === "file" ? m.pimport_from_file() : m.pimport_from({ provider: imp.providerName })}</span>
    {/if}
    <span class="muted">
      · {m.pimport_have({ have: String(c.matched), total: String(imp.total) })}
      {#if c.queued}· {m.pimport_loading({ count: String(c.queued) })}{/if}
      {#if c.missing}· {m.pimport_missing({ count: String(c.missing) })}{/if}
      {#if c.notFound}· {m.pimport_notfound({ count: String(c.notFound) })}{/if}
    </span>
  </p>

  {#if imp.working}
    <div class="working" role="status" aria-live="polite">
      <span class="pulse" aria-hidden="true"></span>
      <span class="muted">{c.pending > 0 ? m.pimport_working_left({ count: String(c.pending) }) : m.pimport_working()}</span>
      <span class="bar" aria-hidden="true"><span class="fill" style:width="{done}%"></span></span>
    </div>
  {:else if imp.lastError}
    <p class="muted hint">{m.pimport_failed_last()}</p>
  {:else if imp.sync && when}
    <p class="muted hint">{m.pimport_synced({ date: when })}</p>
  {/if}
</div>

<style>
  .source {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .line {
    margin: 0;
    font-size: 15px;
    line-height: 1.5;
  }
  .from {
    font-weight: 600;
    color: var(--fj-text);
  }
  a.from {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    text-decoration: underline;
    text-underline-offset: 3px;
    text-decoration-thickness: 1px;
  }
  .hint {
    margin: 0;
    font-size: 13.5px;
  }
  .working {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px 10px;
    font-size: 14px;
  }
  .pulse {
    width: 10px;
    height: 10px;
    border-radius: 5px;
    background: var(--fj-block);
    animation: pulse 1.4s ease-in-out infinite;
  }
  .bar {
    flex: 1 1 140px;
    max-width: 260px;
    height: 4px;
    border-radius: 2px;
    background: var(--fj-track);
    overflow: hidden;
  }
  .fill {
    display: block;
    height: 100%;
    border-radius: 2px;
    background: var(--fj-block);
    transition: width 0.6s ease;
  }
  @keyframes pulse {
    50% {
      opacity: 0.35;
      transform: scale(0.8);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .pulse {
      animation: none;
    }
    .fill {
      transition: none;
    }
  }
</style>
