<script lang="ts">
  // A song of an imported playlist that is not in the library yet, at the place where it will be put:
  // laid out like TrackRow but greyed out, not playable, with a chip that says what is going on.
  import { m } from "../../lib/paraglide/messages.js";
  import type { ImportGap } from "../../lib/api";
  import { duration } from "../../lib/format";
  import Icon from "../ui/Icon.svelte";
  import StatusChip from "../ui/StatusChip.svelte";

  let { gap, busy = false, onwish, onsearch }: { gap: ImportGap; busy?: boolean; onwish?: () => void; onsearch?: () => void } = $props();

  type Shown = { label: string; hint: string; tone: "info" | "wait" | "neutral"; progress?: number };
  const shown = $derived.by<Shown>(() => {
    switch (gap.state) {
      case "matching":
        return { label: m.pgap_matching(), hint: m.pgap_hint_matching(), tone: "info" };
      case "missing":
        return { label: m.pgap_missing(), hint: onwish ? m.pgap_hint_missing() : m.pgap_hint_missing_only(), tone: "info" };
      case "requested":
        return { label: m.pgap_requested(), hint: m.pgap_hint_requested(), tone: "wait" };
      case "wanted":
        return { label: m.pgap_wanted(), hint: m.pgap_hint_wanted(), tone: "wait" };
      case "searching":
        return { label: m.pgap_searching(), hint: m.pgap_hint_searching(), tone: "wait" };
      case "downloading": {
        const p = Math.min(Math.max(gap.progress ?? 0, 0), 1);
        return { label: m.pgap_downloading({ percent: String(Math.round(p * 100)) }), hint: m.pgap_hint_downloading(), tone: "info", progress: p };
      }
      case "importing":
        return { label: m.pgap_importing(), hint: m.pgap_hint_importing(), tone: "info" };
      case "failed":
        return { label: m.pgap_failed(), hint: m.pgap_hint_failed(), tone: "neutral" };
      default:
        return { label: m.pgap_not_found(), hint: m.pgap_hint_not_found(), tone: "neutral" };
    }
  });
  const rg = $derived(gap.releaseGroup);
  const canWish = $derived(gap.state === "missing" && !!rg && !!onwish);
  const canSearch = $derived(!!onsearch && gap.state !== "matching" && gap.state !== "downloading" && gap.state !== "importing");
</script>

<li class="row" title={m.pgap_unavailable()}>
  <div class="track">
    <span class="no muted" aria-hidden="true"><Icon name="clock" size={16} /></span>
    <span class="tile" aria-hidden="true"><Icon name="disc" size={20} /></span>
    <span class="t">
      <span class="title">{gap.title}</span>
      <span class="muted small by">{[gap.artists.join(", "), gap.album || rg?.title].filter(Boolean).join(" · ")}</span>
      <span class="chip-inline"><StatusChip tone={shown.tone} label={shown.label} title={shown.hint} progress={shown.progress} /></span>
    </span>
    <span class="chip-side"><StatusChip tone={shown.tone} label={shown.label} title={shown.hint} progress={shown.progress} /></span>
    {#if canWish}
      <button type="button" class="wish" disabled={busy} aria-label={m.pimport_wish_aria({ album: rg?.title ?? gap.album })} title={m.pimport_wish()} onclick={onwish}>
        <Icon name="plus" size={16} />
        <span class="wish-text">{m.pimport_wish()}</span>
      </button>
    {/if}
    {#if canSearch}
      <button type="button" class="search" aria-label={m.pgap_search_aria({ title: gap.title })} title={m.pgap_search()} onclick={onsearch}>
        <Icon name="search" size={16} />
      </button>
    {/if}
    {#if gap.durationMs > 0}<span class="dim muted small num">{duration(gap.durationMs)}</span>{/if}
  </div>
  <!-- The room of the like button and the menu of TrackRow, so the columns line up. -->
  <span class="spacer" aria-hidden="true"></span>
</li>

<style>
  .row {
    display: flex;
    align-items: center;
    gap: 4px;
    content-visibility: auto;
    contain-intrinsic-size: auto 60px;
    cursor: default;
  }
  .track {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 6px 12px;
    min-height: 58px;
    border-radius: 14px;
  }
  .spacer {
    width: 88px;
    flex-shrink: 0;
  }
  .no {
    width: 28px;
    flex-shrink: 0;
    display: flex;
    justify-content: flex-end;
    opacity: 0.6;
  }
  .tile {
    width: 44px;
    height: 44px;
    flex-shrink: 0;
    border-radius: 10px;
    background: var(--fj-track);
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
    opacity: 0.7;
  }
  .t {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .title {
    font-weight: 600;
    color: var(--fj-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .small {
    font-size: 13px;
  }
  .by {
    opacity: 0.8;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dim {
    opacity: 0.7;
  }
  .chip-inline {
    display: none;
  }
  .chip-side {
    flex-shrink: 0;
  }
  .wish {
    height: 44px;
    padding: 0 16px 0 12px;
    border: 0;
    border-radius: 22px;
    background: var(--fj-tint);
    color: var(--fj-text);
    font-size: 14px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
    flex-shrink: 0;
  }
  .search {
    width: 44px;
    height: 44px;
    padding: 0;
    border: 0;
    border-radius: 22px;
    background: var(--fj-tint);
    color: var(--fj-text);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }
  .search:hover,
  .wish:hover:not(:disabled) {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .wish:disabled {
    opacity: 0.5;
    cursor: default;
  }
  @media (max-width: 720px) {
    .no,
    .chip-side {
      display: none;
    }
    .chip-inline {
      display: block;
      margin-top: 3px;
    }
    /* The wish is offered in the search dialog on phones, so the title keeps its room. */
    .wish,
    .dim {
      display: none;
    }
    .track {
      gap: 8px;
      padding: 6px 4px 6px 8px;
    }
    .tile {
      width: 40px;
      height: 40px;
    }
    .search {
      width: 40px;
      height: 40px;
    }
  }
</style>
