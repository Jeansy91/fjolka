<script lang="ts">
  import { MediaQuery } from "svelte/reactivity";
  import { m } from "../../lib/paraglide/messages.js";
  import { devices } from "../../lib/devices.svelte";
  import { downloads } from "../../lib/downloads.svelte";
  import { player } from "../../lib/player.svelte";
  import { duration } from "../../lib/format";
  import Cover from "../library/Cover.svelte";
  import Icon from "../ui/Icon.svelte";
  import LikeButton from "../library/LikeButton.svelte";
  import LosslessTag from "../library/LosslessTag.svelte";
  import TrackMenu from "../library/TrackMenu.svelte";
  import { prefs } from "../../lib/prefs.svelte";
  import RadioChip from "./RadioChip.svelte";
  import SuggestionChip from "../library/SuggestionChip.svelte";
  import UpNext from "./UpNext.svelte";

  import LyricsPanel from "./LyricsPanel.svelte";
  import DevicePicker from "./DevicePicker.svelte";

  // Queue, lyrics and devices share the space above the player; one at a time.
  let panel = $state<"queue" | "lyrics" | "devices" | null>(null);
  const toggle = (which: "queue" | "lyrics" | "devices") => (panel = panel === which ? null : which);

  const track = $derived(player.current);
  const progress = $derived(player.duration > 0 ? (player.currentTime / player.duration) * 100 : 0);

  const device = $derived(player.outputName || m.cast_device_fallback());

  // What plays somewhere else is only news while this device is quiet.
  const elsewhere = $derived(player.playing || player.casting || player.airplayActive ? undefined : devices.elsewhere);
  const devicesOn = $derived(player.casting || !!devices.elsewhere);

  // Small screens have no side column: its panels are entries of the "⋯" menu.
  // Not rendered on desktop, as hidden entries would break the arrow keys.
  const small = new MediaQuery("(max-width: 900px)");
  const extra = $derived(
    small.current
      ? [
          { icon: "lyrics" as const, label: m.lyrics(), onpick: () => toggle("lyrics") },
          {
            icon: "devices" as const,
            label: m.devices(),
            hint: player.casting ? device : player.airplayActive ? undefined : (elsewhere?.name ?? m.devices_this()),
            onpick: () => toggle("devices"),
          },
          ...(player.airplayAvailable
            ? [{ icon: "airplay" as const, label: m.airplay_label(), onpick: () => player.showAirplayPicker() }]
            : []),
        ]
      : [],
  );

  // Swipe up on the bar (touch, small screens) opens the queue. A tap never
  // moves far enough, so buttons and links keep working.
  let swipe: { id: number; x: number; y: number } | null = null;
  function swipeDown(e: PointerEvent) {
    swipe = null;
    if (e.pointerType === "mouse" || !matchMedia("(max-width: 900px)").matches) return;
    // The "⋯" menu and its dialogs are inside the bar and scroll by themselves.
    if ((e.target as HTMLElement).closest("input, dialog, [popover]")) return;
    swipe = { id: e.pointerId, x: e.clientX, y: e.clientY };
  }
  function swipeMove(e: PointerEvent) {
    if (!swipe || e.pointerId !== swipe.id) return;
    const dx = e.clientX - swipe.x;
    const dy = e.clientY - swipe.y;
    if (dy < -40 && Math.abs(dy) > Math.abs(dx) * 1.5) {
      swipe = null;
      panel = "queue";
    }
  }
  const swipeEnd = () => (swipe = null);

  // Space toggles playback unless the user is typing or on a control.
  function onKeydown(e: KeyboardEvent) {
    const t = e.target as HTMLElement;
    // A dialog on top (adding a device) closes by itself; the panel below stays.
    if (e.key === "Escape" && !t.closest("dialog")) panel = null;
    if (e.code !== "Space" || t.closest("input, textarea, button, a, dialog, [contenteditable]")) return;
    e.preventDefault();
    player.toggle();
  }
</script>

<svelte:window onkeydown={onKeydown} />

<footer
  aria-label={m.player()}
  style:--progress={`${progress}%`}
  onpointerdown={swipeDown}
  onpointermove={swipeMove}
  onpointerup={swipeEnd}
  onpointercancel={swipeEnd}
>
  <span class="grab" aria-hidden="true"></span>
  <div class="now">
    {#if track}
      <a class="cover-link" href={`/albums/${track.album.id}`} aria-label={m.player_open_album({ name: track.album.name })}>
        <Cover albumId={track.album.id} hasCover={track.hasCover} rev={track.coverRev} size="44px" radius="10px" />
      </a>
      <div class="meta">
        <a class="title" href={`/albums/${track.album.id}`}>{track.title}</a>
        <span class="by">
          <a class="artist" href={`/artists/${track.artist.id}`}>{track.artist.name}</a>
          <!-- Only while the file itself is what sounds, not a transcode of it. -->
          {#if prefs.tagged(track) && player.streamsOriginal}<LosslessTag />{/if}
          {#if player.suggestionAt(player.index)}<SuggestionChip />{/if}
        </span>
      </div>
    {:else}
      <div class="empty-cover" aria-hidden="true"></div>
      <div class="meta"><span class="artist">{m.nothing_playing()}</span></div>
    {/if}
    <div class="rate">
      {#if track}<LikeButton {track} />{/if}
      <button
        type="button"
        class="queue-btn mobile-only"
        class:on={panel === "queue"}
        aria-label={m.queue()}
        title={m.queue()}
        aria-expanded={panel === "queue"}
        onclick={() => toggle("queue")}
      >
        <Icon name="queue" />
      </button>
      <!-- One menu for both layouts, so it and its dialogs survive turning a tablet.
           Offline a wide bar would have nothing to put in it. -->
      {#if small.current || (track && !downloads.offline)}
        <TrackMenu current tracks={track ? [track] : []} label={track?.title ?? m.player()} {extra} />
      {/if}
    </div>
  </div>

  <div class="transport">
    <button
      type="button"
      class="ctl"
      class:on={player.shuffled}
      aria-label={m.shuffle()}
      title={player.shuffled ? m.shuffle_off() : m.shuffle_on()}
      aria-pressed={player.shuffled}
      disabled={!track || !!player.radio}
      onclick={() => player.toggleShuffle()}
    >
      <Icon name="shuffle" size={18} />
    </button>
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
    <span class="time num total">{duration(player.duration * 1000)}</span>
  </div>

  <div class="side">
    {#if player.casting}
      <span class="output " title={m.cast_playing_on({ device })}><Icon name="cast" size={13} /><span>{m.cast_playing_on({ device })}</span></span>
    {:else if player.airplayActive}
      <span class="output " title={m.airplay_playing()}><Icon name="airplay" size={13} /><span>{m.airplay_playing()}</span></span>
    {:else if elsewhere}
      {@const text = m.devices_playing_on({ device: elsewhere.name })}
      <button type="button" class="output remote" title={text} onclick={() => (panel = "devices")}><Icon name="devices" size={13} /><span>{text}</span></button>
    {/if}
    <button
      type="button"
      class="queue-btn "
      class:on={panel === "lyrics"}
      aria-label={m.lyrics()}
      title={m.lyrics()}
      aria-expanded={panel === "lyrics"}
      onclick={() => toggle("lyrics")}
    >
      <Icon name="lyrics" />
    </button>
    <button
      type="button"
      class="queue-btn "
      class:on={panel === "queue"}
      aria-label={m.queue()}
      title={m.queue()}
      aria-expanded={panel === "queue"}
      onclick={() => toggle("queue")}
    >
      <Icon name="queue" />
    </button>
    <button
      type="button"
      class="queue-btn"
      class:on={devicesOn || panel === "devices"}
      aria-label={m.devices()}
      title={m.devices()}
      aria-expanded={panel === "devices"}
      onclick={() => toggle("devices")}
    >
      <Icon name="devices" />
    </button>
    {#if player.airplayAvailable}
      <button
        type="button"
        class="queue-btn"
        class:on={player.airplayActive}
        aria-label={m.airplay_label()}
        title={m.airplay_label()}
        onclick={() => player.showAirplayPicker()}
      >
        <Icon name="airplay" />
      </button>
    {/if}
    {#if player.radio}
      <RadioChip compact />
    {:else if !player.casting && !player.airplayActive && !elsewhere}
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
  {#if player.casting}
      <span class="output strip" title={m.cast_playing_on({ device })}><Icon name="cast" size={13} /><span>{m.cast_playing_on({ device })}</span></span>
    {:else if player.airplayActive}
      <span class="output strip" title={m.airplay_playing()}><Icon name="airplay" size={13} /><span>{m.airplay_playing()}</span></span>
    {:else if elsewhere}
      {@const text = m.devices_playing_on({ device: elsewhere.name })}
      <button type="button" class="output strip remote" title={text} onclick={() => (panel = "devices")}><Icon name="devices" size={13} /><span>{text}</span></button>
    {/if}
</footer>

{#if panel === "queue"}
  <UpNext onclose={() => (panel = null)} />
{:else if panel === "lyrics"}
  <LyricsPanel onclose={() => (panel = null)} />
{:else if panel === "devices"}
  <DevicePicker onclose={() => (panel = null)} />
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
    grid-template-columns: minmax(0, 340px) minmax(0, 1fr) minmax(0, 520px);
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
    container-type: inline-size;
  }
  /* No room for the lossless tag beside the artist. */
  @container (max-width: 263px) {
    .by :global(.lossless) {
      display: none;
    }
  }
  /* Small screens have the queue button in there too. */
  @media (max-width: 900px) {
    @container (max-width: 303px) {
      .by :global(.lossless) {
        display: none;
      }
    }
  }
  .rate {
    display: flex;
    flex-shrink: 0;
  }
  .empty-cover {
    width: 44px;
    height: 44px;
    border-radius: 10px;
    background: var(--fj-track);
    flex-shrink: 0;
  }
  .cover-link {
    display: flex;
    flex-shrink: 0;
    border-radius: 10px;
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
  /* Where the sound goes: a flat tint, no outline. */
  .output {
    min-width: 0;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 24px;
    padding: 0 10px 0 8px;
    border-radius: 12px;
    background: var(--fj-tint);
    color: var(--fj-text);
    font-size: 12px;
    font-weight: 600;
    line-height: 1;
  }
  .output :global(svg) {
    flex-shrink: 0;
  }
  .strip {
    display: none;
  }
  button.output {
    border: 0;
  }
  .grab {
    display: none;
  }
  .output span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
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
  .ctl.on {
    background: var(--fj-tint);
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

  /* Below this width the side column has no room for text: where the sound goes
     is a flat strip on top of the bar. */
  @media (max-width: 1500px) {
    .strip {
      display: flex;
      position: absolute;
      left: 0;
      right: 0;
      bottom: 100%;
      height: 24px;
      justify-content: center;
      border-radius: 0;
      background: var(--fj-tint);
    }
    /* The strip is flat; its touch area reaches further up. */
    .strip.remote::before {
      content: "";
      position: absolute;
      inset: -20px 0 0;
    }
    .side .output,
    .status {
      display: none;
    }
  }

  /* Small desktop windows: the seek slider gets its own row below the buttons. */
  @media (min-width: 901px) and (max-width: 1500px) {
    footer {
      /* Wide enough for an artist and the lossless tag beside cover, heart and "⋯". */
      grid-template-columns: minmax(0, 320px) minmax(0, 1fr) auto;
      gap: 12px;
      padding: 0 16px;
    }
    .transport {
      flex-wrap: wrap;
      justify-content: center;
      gap: 0 8px;
    }
    /* The row break. */
    .transport::after {
      content: "";
      flex-basis: 100%;
    }
    .transport > .time,
    .transport > .progress {
      order: 1;
    }
    .play,
    .ctl {
      width: 40px;
      height: 40px;
    }
    .side {
      gap: 4px;
    }
    .side :global(.chip.compact) {
      flex: 0 0 160px;
    }
    .vol {
      width: 100px;
    }
  }

  @media (min-width: 901px) and (max-width: 1100px) {
    footer {
      grid-template-columns: minmax(0, 270px) minmax(0, 1fr) auto;
    }
    /* The radio chip is its icon and the stop button; the title names the seed. */
    .side :global(.chip.compact) {
      flex: none;
      min-width: 0;
    }
    .side :global(.chip .label) {
      display: none;
    }
  }

  @media (max-width: 900px) {
    footer {
      grid-template-columns: minmax(0, 1fr) auto;
      gap: 12px;
      touch-action: none;
    }
    /* An open menu or dialog of the bar scrolls normally. */
    footer:has(:global(dialog), :global([popover])) {
      touch-action: auto;
    }
    /* Like the queue button next to it. */
    .rate :global(.dots) {
      color: var(--fj-text);
    }
    .mobile-only {
      display: flex;
    }
    .transport {
      gap: 4px;
    }
    /* A hint that the bar can be swiped up: a short flat pill, centred on the top edge. */
    .grab {
      display: block;
      position: absolute;
      top: 5px;
      left: 50%;
      width: 36px;
      height: 4px;
      margin-left: -18px;
      border-radius: 2px;
      background: color-mix(in srgb, var(--fj-muted) 45%, transparent);
      pointer-events: none;
    }
    .side,
    .time,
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

  /* Narrow windows: slimmer buttons leave the song its title next to heart, queue and "⋯". */
  @media (max-width: 900px) {
    .now {
      gap: 8px;
    }
    .rate {
      margin-left: auto;
    }
    .ctl,
    .queue-btn,
    .rate > :global(button),
    .rate :global(.dots) {
      width: 40px;
    }
  }

  /* Phones: two rows. Song, heart, queue and "⋯" on top, transport and seek below. */
  @media (max-width: 640px) {
    footer {
      display: flex;
      flex-wrap: wrap;
      align-content: center;
      gap: 4px;
      padding: 0 12px;
    }
    /* The transport's children become items of the bar, so they can be split over both rows. */
    .transport {
      display: contents;
    }
    .transport > * {
      order: 3;
    }
    .now {
      flex: 1 1 0;
    }
    /* The row break. */
    footer::after {
      content: "";
      order: 2;
      flex-basis: 100%;
      height: 0;
    }
    .time {
      display: block;
    }
    .progress {
      display: block;
    }
    input.progress {
      height: 44px;
    }
    /* No hover on touch: the thumb is always there. */
    input.progress::-webkit-slider-thumb {
      opacity: 1;
    }
    input.progress::-moz-range-thumb {
      opacity: 1;
    }
    /* The slider shows the progress. */
    footer::before {
      display: none;
    }
  }
</style>
