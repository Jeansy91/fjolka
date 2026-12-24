<script lang="ts">
  import type { Track } from "../../lib/api";
  import { duration } from "../../lib/format";
  import { player } from "../../lib/player.svelte";
  import Cover from "./Cover.svelte";
  import LosslessTag from "./LosslessTag.svelte";
  import LikeButton from "./LikeButton.svelte";
  import TrackMenu from "./TrackMenu.svelte";

  // A song in a list: cover, title, artist · album, length and like button.
  let {
    track,
    onplay,
    meta,
    reason,
    onremove,
    number,
  }: { track: Track; onplay: () => void; meta?: string; reason?: string; onremove?: () => void; number?: number } = $props();
  const current = $derived(player.current?.id === track.id);
</script>

<li class="row">
  <button type="button" class="track" class:current onclick={onplay}>
    {#if number !== undefined}<span class="no num muted small">{number}</span>{/if}
    <Cover albumId={track.album.id} hasCover={track.hasCover} rev={track.coverRev} size="44px" radius="10px" />
    <span class="t">
      <span class="title">{track.title}</span>
      <span class="sub">
        <span class="muted small">{track.artist.name} · {track.album.name}</span>
        <LosslessTag type={track.lossless} bitDepth={track.bitDepth} sampleRate={track.sampleRate} />
      </span>
      {#if reason}<span class="why small">{reason}</span>{/if}
    </span>
    {#if meta}<span class="muted small meta">{meta}</span>{/if}
    <span class="muted small num">{duration(track.durationMs)}</span>
  </button>
  <LikeButton {track} />
  <TrackMenu tracks={[track]} label={track.title} {onremove} />
</li>

<style>
  .row {
    display: flex;
    align-items: center;
    gap: 4px;
    content-visibility: auto;
    contain-intrinsic-size: auto 60px;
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
    background: var(--fj-bg);
  }
  .track.current {
    background: var(--fj-tint);
    --fj-lossless-fill: var(--fj-surface);
  }
  .no {
    width: 28px;
    flex-shrink: 0;
    text-align: right;
  }
  .t {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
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
  .sub {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .sub .small {
    min-width: 0;
  }
  .t .small {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .t .why {
    color: var(--fj-muted);
    font-size: 12.5px;
    opacity: 0.85;
  }
  @media (max-width: 720px) {
    .meta,
    .no {
      display: none;
    }
  }
</style>
