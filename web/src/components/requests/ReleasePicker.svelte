<script lang="ts">
  // The releases that files were compared with, one row each; the pressed one is shown.
  import { m } from "../../lib/paraglide/messages.js";
  import type { ImportCandidate } from "../../lib/api";
  import Icon from "../ui/Icon.svelte";

  let {
    candidates,
    current,
    labelledby,
    showArtist = false,
    onpick,
  }: {
    candidates: ImportCandidate[];
    /** The mbid of the release shown. */
    current: string;
    labelledby: string;
    showArtist?: boolean;
    onpick: (mbid: string) => void;
  } = $props();

  const facts = (c: ImportCandidate) => [showArtist ? c.artist : "", c.date?.slice(0, 4), c.country, c.format, c.disambiguation].filter(Boolean).join(" · ");
  const size = (c: ImportCandidate) => [m.imp_candidate_tracks({ n: String(c.tracks) }), c.discs > 1 ? m.imp_candidate_discs({ n: String(c.discs) }) : ""].filter(Boolean).join(" · ");
</script>

<div class="releases" role="group" aria-labelledby={labelledby}>
  {#each candidates as c (c.mbid)}
    <button type="button" class="release" aria-pressed={current === c.mbid} onclick={() => onpick(c.mbid)}>
      <span class="what">
        <span class="title">{c.title}</span>{" "}
        {#if facts(c)}<span class="sub">{facts(c)}</span>{" "}{/if}
        <span class="sub">{size(c)}</span>{" "}
        {#if c.best}<span class="best"><Icon name="check" size={14} />{m.imp_candidate_best()}</span>{" "}{/if}
      </span>
      <span class="match">
        <span class="percent num">{m.imp_candidate_percent({ percent: String(Math.round(c.confidence * 100)) })}</span>{" "}
        <span class="sub">{m.imp_candidate_match_word()}</span>
      </span>
    </button>
  {/each}
</div>

<style>
  .releases {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .release {
    display: flex;
    align-items: center;
    gap: 12px;
    width: 100%;
    padding: 12px 16px;
    border-radius: 18px;
    border: 0;
    background: var(--fj-bg);
    text-align: left;
  }
  .release[aria-pressed="true"] {
    background: var(--fj-tint);
  }
  .what {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    overflow-wrap: anywhere;
  }
  .title {
    font-weight: 600;
    font-size: 15px;
  }
  .sub {
    font-size: 13px;
    color: var(--fj-muted);
  }
  .release[aria-pressed="true"] .sub {
    color: var(--fj-text);
  }
  .best {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    font-weight: 700;
  }
  .match {
    flex: none;
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    text-align: right;
  }
  .percent {
    font-size: 20px;
    font-weight: 700;
    white-space: nowrap;
  }
</style>
