<script lang="ts">
  // The status of a background job while it runs: a pulse and title, "done of total", a progress
  // bar (indeterminate while the total is unknown) and, apart from the title, what is being worked
  // on right now. Render it only while the job runs.
  import { m } from "../../lib/paraglide/messages.js";
  import { number } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";

  let {
    label,
    done,
    total,
    detail,
    current,
    percent = true,
  }: {
    /** What the job does, e.g. "Cover werden gesucht". */
    label: string;
    done?: number;
    total?: number;
    /** Replaces the "done of total" text, for jobs without a known total. */
    detail?: string;
    /** What is affected right now. Pass an empty string between items to keep the line's space; leave it out for jobs without one. */
    current?: string;
    percent?: boolean;
  } = $props();

  const known = $derived(total !== undefined && total > 0 && done !== undefined);
  const pct = $derived(known ? Math.max(0, Math.min(100, Math.round((done! / total!) * 100))) : 0);
  const count = $derived(detail ?? (known ? m.job_of({ done: number(done!, prefs.locale), total: number(total!, prefs.locale) }) : ""));
</script>

<div class="job">
  <div class="head">
    <span class="pulse" aria-hidden="true"></span>
    <strong class="title" role="status">{label}</strong>
    {#if count}<span class="count num">{count}</span>{/if}
    {#if known && percent}<span class="pct num">{pct} %</span>{/if}
  </div>
  <div
    class="bar"
    class:indeterminate={!known}
    role="progressbar"
    aria-label={label}
    aria-valuemin={0}
    aria-valuemax={100}
    aria-valuenow={known ? pct : undefined}
    aria-valuetext={count || undefined}
  >
    <span style:width={known ? `${pct}%` : undefined}></span>
  </div>
  {#if current !== undefined}
    <p class="now">
      <span class="k">{m.job_now()}</span>
      <span class="name" title={current || undefined}>{current || " "}</span>
    </p>
  {/if}
</div>

<style>
  .job {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 14px 16px;
    border-radius: 14px;
    background: var(--fj-tint);
  }
  .head {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
  }
  .title {
    font-size: 15px;
    min-width: 0;
  }
  .count,
  .pct {
    font-size: 14px;
    color: var(--fj-muted);
    white-space: nowrap;
  }
  .count {
    margin-left: auto;
  }
  .pct {
    min-width: 4ch;
    text-align: right;
    color: var(--fj-text);
    font-weight: 600;
  }
  .pulse {
    position: relative;
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: var(--fj-text);
    flex-shrink: 0;
  }
  .pulse::after {
    content: "";
    position: absolute;
    inset: 0;
    border-radius: 50%;
    background: var(--fj-text);
    animation: ping 1.6s ease-out infinite;
  }
  @keyframes ping {
    from {
      transform: scale(1);
      opacity: 0.5;
    }
    to {
      transform: scale(2.6);
      opacity: 0;
    }
  }
  .bar {
    height: 8px;
    border-radius: 4px;
    background: var(--fj-surface);
    box-shadow: inset 0 0 0 1px var(--fj-line);
    overflow: hidden;
  }
  .bar span {
    display: block;
    height: 100%;
    border-radius: 4px;
    background: var(--fj-text);
    transition: width 0.4s ease;
  }
  .bar.indeterminate span {
    width: 35%;
    animation: slide 1.4s ease-in-out infinite alternate;
  }
  @keyframes slide {
    from {
      transform: translateX(0);
    }
    to {
      transform: translateX(185%);
    }
  }
  .now {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
    margin: 0;
    font-size: 14px;
    line-height: 1.4;
    min-height: 1.4em;
  }
  .k {
    flex-shrink: 0;
    font-size: 12px;
    font-weight: 600;
    letter-spacing: 0.04em;
    text-transform: uppercase;
    color: var(--fj-muted);
  }
  .name {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 500;
  }
  @media (prefers-reduced-motion: reduce) {
    .pulse::after {
      animation: none;
      opacity: 0.3;
      transform: scale(1.8);
    }
    .bar.indeterminate span {
      animation: none;
    }
  }
</style>
