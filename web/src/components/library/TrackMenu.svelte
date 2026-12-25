<script lang="ts">
  // "⋯" menu for one or more songs: play next, add to the queue or to a playlist.
  // In the player bar it is the current song's menu, after the bar's own entries.
  // It lives in the top layer (Popover API), so scrolling containers and dialogs don't clip it.
  import { tick, type ComponentProps } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import type { Playlist, Track } from "../../lib/api";
  import { anchorSpot } from "../../lib/anchor";
  import { likes } from "../../lib/likes.svelte";
  import { downloads } from "../../lib/downloads.svelte";
  import { player } from "../../lib/player.svelte";
  import { toggleDislike } from "../../lib/ratings";
  import { toast } from "../../lib/toast.svelte";
  import AddToPlaylistDialog from "../playlists/AddToPlaylistDialog.svelte";
  import Icon from "../ui/Icon.svelte";
  import PlaylistNameDialog from "../playlists/PlaylistNameDialog.svelte";

  // `onremove` adds "Remove from playlist" (set by the playlist page),
  // `oninfo` adds "Album info" (set by the album page), `ondelete` "Delete album"
  // (set by the album page for admins).
  // `current` is the player bar: the song is already playing, so it can't be queued,
  // and `extra` are entries of the bar itself, above the song's (which may be none).
  let {
    tracks,
    label,
    onremove,
    oninfo,
    ondelete,
    current = false,
    extra = [],
  }: {
    tracks: Track[];
    label: string;
    onremove?: () => void;
    oninfo?: () => void;
    ondelete?: () => void;
    current?: boolean;
    extra?: { icon: ComponentProps<typeof Icon>["name"]; label: string; hint?: string; onpick: () => void }[];
  } = $props();
  let open = $state(false);
  // What the menu was opened for: the current song may move on while it or a dialog is open.
  let shot = $state.raw<{ tracks: Track[]; label: string }>({ tracks: [], label: "" });
  let root: HTMLDivElement;
  let trigger: HTMLButtonElement;
  let menu = $state<HTMLDivElement>();

  let adding = $state(false);
  let creating = $state(false);

  function place() {
    if (!menu) return;
    menu.style.maxHeight = "none";
    const spot = anchorSpot(
      trigger.getBoundingClientRect(),
      { width: menu.offsetWidth, height: menu.offsetHeight },
      { width: document.documentElement.clientWidth, height: window.innerHeight },
    );
    menu.style.left = `${spot.left}px`;
    menu.style.top = `${spot.top}px`;
    menu.style.maxHeight = `${spot.maxHeight}px`;
  }

  const items = () => [...(menu?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];

  async function show() {
    shot = { tracks, label };
    open = true;
    await tick();
    if (!menu) return;
    menu.showPopover();
    place();
    items()[0]?.focus({ preventScroll: true });
  }

  function hide(refocus = false) {
    open = false;
    if (refocus) trigger.focus({ preventScroll: true });
  }

  $effect(() => {
    if (!open) return;
    const outside = (e: PointerEvent) => {
      if (!root.contains(e.target as Node)) hide();
    };
    const moved = (e: Event) => {
      if (e.target instanceof Node && menu?.contains(e.target)) return;
      place();
    };
    document.addEventListener("pointerdown", outside, true);
    window.addEventListener("scroll", moved, true);
    window.addEventListener("resize", moved);
    return () => {
      document.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("scroll", moved, true);
      window.removeEventListener("resize", moved);
    };
  });

  function onkeydown(e: KeyboardEvent) {
    if (!open) return;
    if (e.key === "Escape") {
      // Keep a surrounding dialog open.
      e.preventDefault();
      e.stopPropagation();
      hide(true);
      return;
    }
    if (e.key === "Tab") {
      // Tab then moves on from the button.
      hide(true);
      return;
    }
    const list = items();
    const at = list.indexOf(document.activeElement as HTMLElement);
    let to: number;
    if (e.key === "ArrowDown") to = (at + 1) % list.length;
    else if (e.key === "ArrowUp") to = (at <= 0 ? list.length : at) - 1;
    else if (e.key === "Home") to = 0;
    else if (e.key === "End") to = list.length - 1;
    else return;
    e.preventDefault();
    e.stopPropagation();
    list[to]?.focus();
  }

  // Dialogs that are removed don't hand the focus back themselves.
  async function refocus() {
    await tick();
    trigger?.focus({ preventScroll: true });
  }

  function addToPlaylist() {
    hide(true);
    adding = true;
  }

  async function newPlaylist() {
    adding = false;
    await refocus();
    creating = true;
  }

  function created(p: Playlist) {
    creating = false;
    refocus();
    toast.show(m.playlist_created({ name: p.name }));
  }

  function pick(onpick: () => void) {
    hide(true);
    onpick();
  }

  function info() {
    hide(true);
    oninfo?.();
  }

  function deleteAlbum() {
    hide(true);
    ondelete?.();
  }

  function remove() {
    hide();
    onremove?.();
  }

  function act(next: boolean) {
    open = false;
    if (next) player.playNext(shot.tracks);
    else player.enqueue(shot.tracks);
    const one = shot.tracks.length === 1;
    toast.show(
      one
        ? next
          ? m.queued_next({ title: shot.tracks[0].title })
          : m.queued_end({ title: shot.tracks[0].title })
        : next
          ? m.queued_album_next({ count: String(shot.tracks.length) })
          : m.queued_album_end({ count: String(shot.tracks.length) }),
    );
  }

  function dislike() {
    hide(true);
    void toggleDislike(shot.tracks[0]);
  }

  async function startRadio() {
    open = false;
    try {
      if (!(await player.startRadio("track", shot.tracks[0].id))) toast.show(m.radio_nothing());
    } catch {
      toast.show(m.radio_failed());
    }
  }

  function onfocusout(e: FocusEvent) {
    // Without a related target (Safari doesn't focus clicked buttons) the outside-click handler decides.
    if (e.relatedTarget && !root.contains(e.relatedTarget as Node)) hide();
  }
</script>

{#snippet thumb()}
  <button role="menuitem" type="button" onclick={dislike}>
    <Icon name="thumbdown" solid={likes.isDisliked(shot.tracks[0])} />{likes.isDisliked(shot.tracks[0]) ? m.undislike() : m.dislike()}
  </button>
{/snippet}

<!-- svelte-ignore a11y_no_static_element_interactions (focus and key handling only) -->
<div class="track-menu" bind:this={root} {onfocusout} {onkeydown}>
  <button
    bind:this={trigger}
    type="button"
    class="dots"
    aria-label={m.more_actions({ name: label })}
    aria-haspopup="menu"
    aria-expanded={open}
    onclick={() => (open ? hide() : show())}
  >
    <Icon name="dots" />
  </button>
  {#if open}
    <div bind:this={menu} class="menu card" role="menu" popover="manual">
      {#each extra as item (item.label)}
        <button role="menuitem" type="button" onclick={() => pick(item.onpick)}>
          <Icon name={item.icon} />{item.label}
          {#if item.hint}<span class="hint">{item.hint}</span>{/if}
        </button>
      {/each}
      {#if extra.length && shot.tracks.length && !downloads.offline}
        <div class="sep" role="separator"></div>
      {/if}
      {#if !current}
        <button role="menuitem" type="button" onclick={() => act(true)}><Icon name="playnext" />{m.play_next()}</button>
        <button role="menuitem" type="button" onclick={() => act(false)}><Icon name="queue" />{m.add_to_queue()}</button>
      {/if}
      {#if !downloads.offline}
        {#if current && shot.tracks.length === 1}{@render thumb()}{/if}
        {#if !current || shot.tracks.length}
          <button role="menuitem" type="button" onclick={addToPlaylist}><Icon name="plus" />{m.add_to_playlist()}</button>
        {/if}
        {#if shot.tracks.length === 1}
          <button role="menuitem" type="button" onclick={startRadio}><Icon name="radio" />{m.radio_song_start()}</button>
          {#if !current}{@render thumb()}{/if}
        {/if}
      {/if}
      {#if onremove}
        <button role="menuitem" type="button" onclick={remove}><Icon name="close" />{m.playlist_remove()}</button>
      {/if}
      {#if oninfo}
        <button role="menuitem" type="button" onclick={info}><Icon name="info" />{m.album_info()}</button>
      {/if}
      {#if ondelete}
        <div class="sep" role="separator"></div>
        <button role="menuitem" type="button" onclick={deleteAlbum}><Icon name="trash" />{m.album_delete()}</button>
      {/if}
    </div>
  {/if}
</div>

{#if adding}
  <AddToPlaylistDialog
    tracks={shot.tracks}
    label={shot.label}
    onclose={() => {
      adding = false;
      refocus();
    }}
    onnew={newPlaylist}
  />
{/if}

{#if creating}
  <PlaylistNameDialog
    trackIds={shot.tracks.map((t) => t.id)}
    onclose={() => {
      creating = false;
      refocus();
    }}
    ondone={created}
  />
{/if}

<style>
  .track-menu {
    flex-shrink: 0;
  }
  .dots {
    width: 44px;
    height: 44px;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .dots:hover,
  .dots[aria-expanded="true"] {
    background: var(--fj-bg);
    color: var(--fj-text);
  }
  .menu {
    position: fixed;
    inset: auto;
    margin: 0;
    border: 0;
    color: var(--fj-text);
    min-width: 250px;
    max-width: calc(100vw - 16px);
    padding: 6px;
    overflow-y: auto;
    overscroll-behavior: contain;
    box-shadow:
      0 0 0 1px var(--fj-line),
      0 16px 40px -16px rgb(0 0 0 / 0.35);
  }
  .menu:popover-open {
    display: flex;
    flex-direction: column;
  }
  .menu button {
    flex-shrink: 0;
    height: 44px;
    padding: 0 12px;
    border: 0;
    border-radius: 12px;
    background: transparent;
    text-align: left;
    font-size: 15px;
    display: flex;
    align-items: center;
    gap: 12px;
    white-space: nowrap;
  }
  .menu button:hover,
  .menu button:focus-visible {
    background: var(--fj-tint);
  }
  .hint {
    margin-left: auto;
    padding-left: 12px;
    max-width: 160px;
    overflow: hidden;
    text-overflow: ellipsis;
    font-size: 13px;
    color: var(--fj-muted);
  }
  .sep {
    flex-shrink: 0;
    height: 1px;
    margin: 6px 12px;
    background: var(--fj-line);
  }
</style>
