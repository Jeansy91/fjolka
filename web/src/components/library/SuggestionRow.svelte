<script lang="ts">
  // A song that is not in the playlist but fits it. It sits between the songs of the playlist, tinted
  // and with a marker on the left; "+" makes it a real entry, "×" drops it. Same height as a TrackRow.
  import { m } from "../../lib/paraglide/messages.js";
  import type { Track } from "../../lib/api";
  import { duration } from "../../lib/format";
  import { player } from "../../lib/player.svelte";
  import Cover from "./Cover.svelte";
  import Icon from "../ui/Icon.svelte";
  import SuggestionChip from "./SuggestionChip.svelte";

  let {
    track,
    reason,
    onplay,
    onadd,
    ondismiss,
    busy = false,
  }: { track: Track; reason: string; onplay: () => void; onadd: () => void; ondismiss: () => void; busy?: boolean } = $props();
  const current = $derived(player.current?.id === track.id);
</script>

<li class="row">
  <button type="button" class="track" class:current onclick={onplay}>
    <span class="spark" aria-hidden="true"><Icon name="sparkle" size={14} /></span>
    <Cover albumId={track.album.id} hasCover={track.hasCover} rev={track.coverRev} size="44px" radius="10px" />
    <span class="t">
      <span class="head">
        <span class="title">{track.title}</span>
        <SuggestionChip />
      </span>
      <span class="muted small by">{track.artist.name}<span class="album">{" · "}{track.album.name}</span><span class="why-mobile">{" · "}{reason}</span></span>
    </span>
    <span class="muted small why">{reason}</span>
    <span class="muted small num dur">{duration(track.durationMs)}</span>
  </button>
  <button type="button" class="act add" disabled={busy} aria-label={m.playlist_suggestion_add({ title: track.title })} title={m.add_to_playlist()} onclick={onadd}>
    <Icon name="plus" size={18} />
  </button>
  <button type="button" class="act" aria-label={m.playlist_suggestion_dismiss({ title: track.title })} title={m.close()} onclick={ondismiss}>
    <Icon name="close" size={16} />
  </button>
</li>

<style>
  .row {
    display: flex;
    align-items: center;
    gap: 4px;
    border-radius: 14px;
    background: color-mix(in srgb, var(--fj-alt-tint) 70%, transparent);
  }
  .track {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 6px 12px;
    min-height: 58px;
    border: 0;
    border-radius: 14px;
    background: transparent;
    text-align: left;
  }
  .track:hover {
    background: var(--fj-alt-tint);
  }
  .track.current {
    background: var(--fj-tint);
  }
  .spark {
    width: 28px;
    flex-shrink: 0;
    display: flex;
    justify-content: flex-end;
    color: var(--fj-muted);
  }
  .t {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .title {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .small {
    font-size: 13px;
  }
  .by {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .why-mobile {
    display: none;
  }
  .why {
    flex: 0 1 220px;
    min-width: 0;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
    line-height: 1.3;
  }
  /* Same size as the like and menu buttons of a TrackRow, so duration, "+" and
     "×" line up with the duration, heart and menu columns of the songs. */
  .act {
    width: 44px;
    height: 44px;
    flex-shrink: 0;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .act:hover,
  .act:focus-visible {
    background: var(--fj-bg);
    color: var(--fj-text);
  }
  .add {
    background: var(--fj-surface);
    color: var(--fj-text);
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .add:disabled {
    opacity: 0.5;
  }
  @media (max-width: 720px) {
    .spark,
    .why,
    .album {
      display: none;
    }
    .why-mobile {
      display: inline;
    }
    /* The reason wraps to a second line instead of being cut off. */
    .by {
      white-space: normal;
      display: -webkit-box;
      -webkit-box-orient: vertical;
      -webkit-line-clamp: 2;
      line-clamp: 2;
      line-height: 1.25;
    }
    .row {
      min-height: 58px;
    }
  }
</style>
