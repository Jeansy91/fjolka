<script lang="ts">
  // Admin dialog to make an album's cover square: keep a section of it (drag
  // and zoom, which also cuts away scan edges) or stretch it. The stage is a
  // live preview; the server does the actual work.
  import { onMount } from "svelte";
  import { api, ApiError, coverUrl } from "../../lib/api";
  import { covers } from "../../lib/covers.svelte";
  import { number } from "../../lib/format";
  import { m } from "../../lib/paraglide/messages.js";
  import { prefs } from "../../lib/prefs.svelte";
  import { MAX_ZOOM, resultSide } from "../../lib/squareCrop";
  import { SquareCrop } from "../../lib/squareCrop.svelte";
  import { toast } from "../../lib/toast.svelte";
  import Modal from "../ui/Modal.svelte";

  let {
    albumId,
    title,
    rev,
    onclose,
    onchanged,
  }: {
    albumId: number;
    title: string;
    /** The cover revision that is shown; the server refuses another one. */
    rev: number;
    onclose: () => void;
    onchanged: (change: { coverRev: number; hasCover: boolean }) => void;
  } = $props();

  let dialog: Modal;
  let mode = $state<"crop" | "stretch">("crop");
  let src = $state("");
  let problem = $state("");
  let busy = $state(false);
  /** The cover is another one now: what is shown here can't be saved. */
  let stale = $state(false);
  let maxSize = $state(0);

  const crop = new SquareCrop();
  const place = $derived(mode === "crop" ? crop.placement : { width: 100, height: 100, left: 0, top: 0 });
  const side = $derived(src ? resultSide(mode, crop.width, crop.height, crop.pixels.size, maxSize) : 0);
  const n = (v: number) => number(v, prefs.locale);

  onMount(() => {
    const ctrl = new AbortController();
    let url = "";
    (async () => {
      try {
        // Ask the server again even if cached: the square is chosen on the
        // pixels of exactly the picture it will cut.
        const res = await fetch(coverUrl(albumId, undefined, rev), { cache: "no-cache", signal: ctrl.signal });
        if (!res.ok) throw new Error(String(res.status));
        url = URL.createObjectURL(await res.blob());
        const img = new Image();
        img.src = url;
        await img.decode().catch(() => {});
        if (ctrl.signal.aborted) return URL.revokeObjectURL(url);
        if (!img.naturalWidth || !img.naturalHeight) return void (problem = m.square_unreadable());
        crop.load(img.naturalWidth, img.naturalHeight);
        src = url;
      } catch {
        if (!ctrl.signal.aborted) problem = m.square_load_failed();
      }
    })();
    api.artworkSettings().then((a) => (maxSize = a.maxSize)).catch(() => {});
    return () => {
      ctrl.abort();
      if (url) URL.revokeObjectURL(url);
    };
  });

  async function save() {
    busy = true;
    problem = "";
    try {
      const change = await api.squareCover(albumId, { mode, ...crop.pixels, rev });
      covers.set(albumId, change.coverRev);
      onchanged(change);
      toast.show(m.square_done());
      dialog.close();
    } catch (e) {
      const code = e instanceof ApiError ? e.code : undefined;
      stale = code === "cover_changed";
      problem = stale
        ? m.square_changed()
        : code === "unsupported_image"
          ? m.square_unreadable()
          : code === "image_too_large"
            ? m.cover_upload_too_large()
            : m.square_failed();
      busy = false;
    }
  }
</script>

<Modal bind:this={dialog} title={m.square_action()} subtitle={title} width={440} {onclose}>
  <div class="seg" role="group" aria-label={m.square_mode()}>
    <button type="button" aria-pressed={mode === "crop"} onclick={() => (mode = "crop")}>{m.square_crop()}</button>
    <button type="button" aria-pressed={mode === "stretch"} onclick={() => (mode = "stretch")}>{m.square_stretch()}</button>
  </div>

  <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (the picture is moved with pointer and keys) -->
  <div
    class="stage"
    class:movable={mode === "crop"}
    role={mode === "crop" ? "application" : "img"}
    tabindex={mode === "crop" ? 0 : -1}
    aria-label={mode === "crop" ? m.square_area() : m.square_preview()}
    onpointerdown={(e) => mode === "crop" && crop.down(e)}
    onpointermove={(e) => mode === "crop" && crop.move(e)}
    onpointerup={crop.up}
    onpointercancel={crop.up}
    onwheel={(e) => mode === "crop" && crop.wheel(e)}
    onkeydown={(e) => mode === "crop" && crop.key(e)}
  >
    {#if src}
      <img {src} alt="" draggable="false" style:width="{place.width}%" style:height="{place.height}%" style:left="{place.left}%" style:top="{place.top}%" />
    {:else if !problem}
      <span class="muted loading" role="status">{m.square_loading()}</span>
    {/if}
  </div>

  <p class="sizes num" aria-live="polite">
    {src ? m.square_size({ width: n(crop.width), height: n(crop.height), side: n(side) }) : "\u00a0"}
  </p>

  <!-- Only hidden while stretching, so that the dialog keeps its height. -->
  <div class="cropping" class:off={mode !== "crop"}>
    <p class="muted">{m.square_hint()}</p>
    <label>
      <span>{m.square_zoom()}</span>
      <input type="range" min="1" max={MAX_ZOOM} step="0.01" value={crop.zoom} disabled={!src || mode !== "crop"} oninput={(e) => crop.setZoom(Number(e.currentTarget.value))} />
    </label>
  </div>
  <p class="muted keep">{m.square_keep({ action: m.cover_change() })}</p>
  {#if problem}<p class="note" role="alert">{problem}</p>{/if}

  {#snippet footer()}
    <button type="button" class="btn cancel" onclick={() => dialog.close()}>{m.cancel()}</button>
    <button type="button" class="btn btn-primary" disabled={!src || busy || stale} onclick={save}>{m.save()}</button>
  {/snippet}
</Modal>

<style>
  p {
    margin: 0;
  }
  .seg {
    display: inline-flex;
    align-self: center;
    flex-shrink: 0;
    padding: 4px;
    gap: 2px;
    border-radius: 22px;
    background: var(--fj-bg);
    max-width: 100%;
  }
  .seg button {
    height: 36px;
    padding: 0 16px;
    border: 0;
    border-radius: 18px;
    background: transparent;
    color: var(--fj-muted);
    font-size: 14px;
    white-space: nowrap;
  }
  .seg button:hover {
    color: var(--fj-text);
  }
  .seg button[aria-pressed="true"] {
    background: var(--fj-surface);
    color: var(--fj-text);
    font-weight: 600;
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .stage {
    position: relative;
    align-self: center;
    flex-shrink: 0;
    width: min(340px, 100%);
    aspect-ratio: 1;
    border-radius: 6px;
    overflow: hidden;
    background: var(--fj-track);
    display: flex;
    align-items: center;
    justify-content: center;
    user-select: none;
    -webkit-user-select: none;
  }
  .stage.movable {
    cursor: grab;
    touch-action: none;
  }
  .stage.movable:active {
    cursor: grabbing;
  }
  img {
    position: absolute;
    max-width: none;
    pointer-events: none;
  }
  .sizes {
    text-align: center;
    font-weight: 600;
  }
  .cropping {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .cropping.off {
    visibility: hidden;
  }
  .cropping p,
  .keep {
    text-align: center;
    font-size: 14px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  input {
    width: 100%;
    height: 44px;
    margin: 0;
    accent-color: var(--fj-text);
  }
  .note {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .cancel {
    background: transparent;
    color: var(--fj-text);
  }
</style>
