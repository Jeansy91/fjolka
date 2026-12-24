<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import type { Playlist } from "../../lib/api";
  import { downloads } from "../../lib/downloads.svelte";
  import OnDevice from "../library/OnDevice.svelte";
  import Icon from "../ui/Icon.svelte";
  import MixCover from "../discover/MixCover.svelte";

  // showOwner: a playlist of somebody else, shown with its owner. Own public playlists get a "Shared" chip.
  let { playlist, onplay, busy = false, showOwner = false }: { playlist: Playlist; onplay: () => void; busy?: boolean; showOwner?: boolean } = $props();
  const count = $derived(m.track_count({ count: String(playlist.songCount) }));
</script>

<div class="card-pl">
  <div class="wrap">
    <a class="face" href={`/playlists/${playlist.id}`} aria-label={m.playlist_open({ name: playlist.name })}>
      <MixCover mix={playlist} radius="18px" />
    </a>
    <!-- Top right: the shared chip is top left, play bottom right. -->
    {#if downloads.complete("playlist", playlist.id)}<span class="kept"><OnDevice size={22} /></span>{/if}
    {#if playlist.own && playlist.public}
      <span class="chip"><Icon name="people" size={14} />{m.playlist_shared_chip()}</span>
    {/if}
    {#if playlist.songCount > 0}
      <button type="button" class="play" aria-label={m.playlist_play({ name: playlist.name })} disabled={busy} onclick={onplay}>
        <Icon name="play" size={20} />
      </button>
    {/if}
  </div>
  <a class="text" href={`/playlists/${playlist.id}`} tabindex="-1" aria-hidden="true">
    <span class="title">{playlist.name}</span>
    <span class="sub num">{showOwner ? `${m.playlist_by({ name: playlist.owner })} · ${count}` : count}</span>
  </a>
</div>

<style>
  .card-pl {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 10px 10px 14px;
    border-radius: 26px;
    background: var(--fj-surface);
    box-shadow: 0 0 0 1px var(--fj-line);
    min-width: 0;
  }
  .wrap {
    position: relative;
  }
  .face {
    display: block;
    border-radius: 18px;
  }
  .face:focus-visible {
    outline: 3px solid var(--fj-text);
    outline-offset: 2px;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 0 6px;
    min-width: 0;
  }
  .title {
    font-size: 17px;
    font-weight: 700;
    letter-spacing: -0.01em;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sub {
    font-size: 14px;
    color: var(--fj-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .kept {
    position: absolute;
    right: 8px;
    top: 8px;
    display: flex;
  }
  .chip {
    position: absolute;
    left: 8px;
    top: 8px;
    height: 26px;
    padding: 0 10px 0 8px;
    border-radius: 13px;
    background: color-mix(in srgb, var(--fj-surface) 88%, transparent);
    color: var(--fj-text);
    font-size: 13px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    pointer-events: none;
  }
  .play {
    position: absolute;
    right: 10px;
    bottom: 10px;
    width: 48px;
    height: 48px;
    border-radius: 24px;
    border: 0;
    background: var(--fj-block);
    color: var(--fj-on-block);
    display: flex;
    align-items: center;
    justify-content: center;
    box-shadow: 0 8px 20px -8px rgb(0 0 0 / 0.5);
    opacity: 0;
    transform: translateY(6px);
    transition:
      opacity 0.15s,
      transform 0.15s;
  }
  .card-pl:hover .play,
  .play:focus-visible {
    opacity: 1;
    transform: none;
  }
  .play:disabled {
    cursor: progress;
  }
  @media (hover: none) {
    .play {
      opacity: 1;
      transform: none;
    }
  }
</style>
