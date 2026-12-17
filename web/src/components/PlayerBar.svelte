<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { player } from "../lib/player.svelte";
  import { duration } from "../lib/format";
  import Cover from "./Cover.svelte";
  import Icon from "./Icon.svelte";
  import LikeButton from "./LikeButton.svelte";
  import RadioChip from "./RadioChip.svelte";
  import SuggestionChip from "./SuggestionChip.svelte";
  import UpNext from "./UpNext.svelte";

  import LyricsPanel from "./LyricsPanel.svelte";

  // Queue and lyrics share the space above the player; one at a time.
  let queueOpen = $state(false);
  let lyricsOpen = $state(false);

  const track = $derived(player.current);
  const progress = $derived(player.duration > 0 ? (player.currentTime / player.duration) * 100 : 0);

  // Space toggles playback unless the user is typing or on a control.
  function onKeydown(e: KeyboardEvent) {
    if (e.key === "Escape") queueOpen = lyricsOpen = false;
    const t = e.target as HTMLElement;
    if (e.code !== "Space" || t.closest("input, textarea, button, a, [contenteditable]")) return;
    e.preventDefault();
    player.toggle();
  }
</script>

<svelte:window onkeydown={onKeydown} />

<footer aria-label={m.player()} style:--progress={`${progress}%`}>
  <div class="now">
    {#if track}
      <Cover albumId={track.album.id} hasCover={track.hasCover} rev={track.coverRev} size="44px" radius="10px" />
      <div class="meta">
        <a class="title" href={`/albums/${track.album.id}`}>{track.title}</a>
        <span class="by">
          <a class="artist" href={`/artists/${track.artist.id}`}>{track.artist.name}</a>
          {#if player.suggestionAt(player.index)}<SuggestionChip />{/if}
        </span>
      </div>
      <LikeButton {track} />
    {:else}
      <div class="empty-cover" aria-hidden="true"></div>
      <div class="meta"><span class="artist">{m.nothing_playing()}</span></div>
    {/if}
  </div>

  <div class="transport">
    <button type="button" class="ctl" aria-label={m.previous()} disabled={!track} onclick={() => player.previous()}>
      <Icon name="prev" size={16} />
    </button>
    <button
      type="button"
      class="play"
      aria-label={player.playing ? m.pause() : m.play()}
      disabled={!track}
      onclick={() => player.toggle()}
    >
      <Icon name={player.playing ? "pause" : "play"} size={16} />
    </button>
    <button type="button" class="ctl" aria-label={m.next()} disabled={!track} onclick={() => player.next()}>
      <Icon name="next" size={16} />
    </button>
    <span class="time num">{duration(player.currentTime * 1000)}</span>
    <input
      class="progress"
      type="range"
      min="0"
      max={player.duration || 0}
      step="0.1"
      value={player.currentTime}
      style:--p={`${progress}%`}
      aria-label={m.seek()}
      aria-valuetext={`${duration(player.currentTime * 1000)} / ${duration(player.duration * 1000)}`}
      disabled={!track}
      oninput={(e) => player.seek(Number(e.currentTarget.value))}
    />
    <span class="time num">{duration(player.duration * 1000)}</span>
    <button
      type="button"
      class="queue-btn mobile-only"
      class:on={lyricsOpen}
      aria-label={m.lyrics()}
      title={m.lyrics()}
      aria-expanded={lyricsOpen}
      onclick={() => ((lyricsOpen = !lyricsOpen), (queueOpen = false))}
    >
      <Icon name="mic" />
    </button>
    <button
      type="button"
      class="queue-btn mobile-only"
      class:on={queueOpen}
      aria-label={m.queue()}
      title={m.queue()}
      aria-expanded={queueOpen}
      onclick={() => ((queueOpen = !queueOpen), (lyricsOpen = false))}
    >
      <Icon name="queue" />
    </button>
  </div>

  <div class="side">
    <button
      type="button"
      class="queue-btn "
      class:on={lyricsOpen}
      aria-label={m.lyrics()}
      title={m.lyrics()}
      aria-expanded={lyricsOpen}
      onclick={() => ((lyricsOpen = !lyricsOpen), (queueOpen = false))}
    >
      <Icon name="mic" />
    </button>
    <button
      type="button"
      class="queue-btn "
      class:on={queueOpen}
      aria-label={m.queue()}
      title={m.queue()}
      aria-expanded={queueOpen}
      onclick={() => ((queueOpen = !queueOpen), (lyricsOpen = false))}
    >
      <Icon name="queue" />
    </button>
    {#if player.radio}
      <RadioChip compact />
    {:else}
      <span class="status">{m.radio_off()}</span>
    {/if}
    <label class="vol">
      <Icon name={player.volume === 0 ? "mute" : "volume"} />
      <span class="visually-hidden">{m.volume()}</span>
      <input
        type="range"
        min="0"
        max="1"
        step="0.01"
        value={player.volume}
        style:--p={`${player.volume * 100}%`}
        oninput={(e) => player.setVolume(Number(e.currentTarget.value))}
      />
    </label>
  </div>
</footer>

{#if queueOpen}
  <UpNext onclose={() => (queueOpen = false)} />
{/if}
{#if lyricsOpen}
  <LyricsPanel onclose={() => (lyricsOpen = false)} />
{/if}

<style>
  footer {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: 20;
    height: var(--fj-player-h);
    display: grid;
    grid-template-columns: minmax(0, 280px) minmax(0, 1fr) minmax(0, 440px);
    align-items: center;
    gap: 32px;
    padding: 0 var(--fj-gutter);
    background: var(--fj-surface);
    border-top: 1px solid var(--fj-line);
  }
  .now {
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
  }
  .empty-cover {
    width: 44px;
    height: 44px;
    border-radius: 10px;
    background: var(--fj-track);
    flex-shrink: 0;
  }
  .meta {
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .by {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .title,
  .artist {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .title {
    font-size: 15px;
    font-weight: 600;
  }
  .artist {
    font-size: 14px;
    color: var(--fj-muted);
  }
  a:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .transport {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .play {
    width: 44px;
    height: 44px;
    border-radius: 22px;
    border: 0;
    background: var(--fj-text);
    color: var(--fj-bg);
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }
  .ctl {
    width: 44px;
    height: 44px;
    border-radius: 22px;
    border: 0;
    background: transparent;
    color: var(--fj-text);
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }
  button:disabled {
    opacity: 0.4;
    cursor: default;
  }
  .time {
    font-size: 13px;
    color: var(--fj-muted);
    min-width: 36px;
    text-align: center;
  }

  /* 4 px track with a filled part; the thumb only shows on hover/focus. */
  input[type="range"] {
    -webkit-appearance: none;
    appearance: none;
    flex: 1;
    min-width: 0;
    height: 20px;
    background: transparent;
    margin: 0;
    cursor: pointer;
  }
  input[type="range"]::-webkit-slider-runnable-track {
    height: 4px;
    border-radius: 2px;
    background: linear-gradient(var(--fj-text), var(--fj-text)) 0 / var(--p, 0%) 100% no-repeat var(--fj-track);
  }
  input[type="range"]::-moz-range-track {
    height: 4px;
    border-radius: 2px;
    background: linear-gradient(var(--fj-text), var(--fj-text)) 0 / var(--p, 0%) 100% no-repeat var(--fj-track);
  }
  input[type="range"]::-webkit-slider-thumb {
    -webkit-appearance: none;
    width: 14px;
    height: 14px;
    margin-top: -5px;
    border-radius: 7px;
    background: var(--fj-text);
    opacity: 0;
  }
  input[type="range"]::-moz-range-thumb {
    width: 14px;
    height: 14px;
    border: 0;
    border-radius: 7px;
    background: var(--fj-text);
    opacity: 0;
  }
  input[type="range"]:hover::-webkit-slider-thumb,
  input[type="range"]:focus-visible::-webkit-slider-thumb {
    opacity: 1;
  }
  input[type="range"]:hover::-moz-range-thumb,
  input[type="range"]:focus-visible::-moz-range-thumb {
    opacity: 1;
  }
  input[type="range"]:disabled {
    cursor: default;
  }
  .side {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 16px;
    font-size: 14px;
    color: var(--fj-muted);
  }
  .queue-btn {
    width: 44px;
    height: 44px;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-text);
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }
  .queue-btn:hover {
    background: var(--fj-bg);
  }
  .queue-btn.on {
    background: var(--fj-tint);
  }
  .mobile-only {
    display: none;
  }
  .status {
    white-space: nowrap;
  }
  .vol {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 110px;
    flex-shrink: 0;
    color: var(--fj-text);
  }

  @media (max-width: 900px) {
    footer {
      grid-template-columns: minmax(0, 1fr) auto;
      gap: 12px;
    }
    .mobile-only {
      display: flex;
    }
    .side,
    .time,
    .ctl,
    .progress {
      display: none;
    }
    /* Keep a thin progress line along the top edge on small screens. */
    footer::before {
      content: "";
      position: absolute;
      left: 0;
      top: -1px;
      height: 2px;
      width: var(--progress, 0%);
      background: var(--fj-text);
    }
  }
</style>
