<script lang="ts">
  // Choose the part of a picture that becomes the profile picture: drag and zoom it in a round
  // preview. What is uploaded is a 512 px JPEG of the square around the circle.
  import { onMount } from "svelte";
  import { api } from "../../lib/api";
  import { m } from "../../lib/paraglide/messages.js";
  import { session } from "../../lib/session.svelte";
  import Modal from "../ui/Modal.svelte";

  let { file, onclose }: { file: File; onclose: () => void } = $props();

  const OUTPUT = 512;
  const MAX_ZOOM = 5;

  let src = $state("");
  let image = $state<HTMLImageElement | null>(null);
  let unreadable = $state(false);
  let busy = $state(false);
  let failed = $state(false);

  // The visible square: its zoom and its centre in pixels of the picture.
  let zoom = $state(1);
  let cx = $state(0);
  let cy = $state(0);
  const side = $derived(image ? Math.min(image.naturalWidth, image.naturalHeight) / zoom : 1);

  onMount(() => {
    const url = URL.createObjectURL(file);
    const img = new Image();
    img.src = url;
    img.decode().then(
      () => {
        if (!img.naturalWidth || !img.naturalHeight) return void (unreadable = true);
        src = url;
        cx = img.naturalWidth / 2;
        cy = img.naturalHeight / 2;
        image = img;
      },
      () => (unreadable = true),
    );
    return () => URL.revokeObjectURL(url);
  });

  // Keep the square inside the picture, so that the circle is always covered.
  function moveTo(x: number, y: number) {
    if (!image) return;
    const half = side / 2;
    cx = Math.min(Math.max(x, half), image.naturalWidth - half);
    cy = Math.min(Math.max(y, half), image.naturalHeight - half);
  }
  function setZoom(value: number) {
    zoom = Math.min(Math.max(value, 1), MAX_ZOOM);
    moveTo(cx, cy);
  }

  let drag: { id: number; x: number; y: number } | null = null;
  function down(e: PointerEvent) {
    if (drag || e.button !== 0) return;
    drag = { id: e.pointerId, x: e.clientX, y: e.clientY };
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
  }
  function move(e: PointerEvent) {
    if (drag?.id !== e.pointerId) return;
    const scale = side / (e.currentTarget as HTMLElement).clientWidth;
    moveTo(cx - (e.clientX - drag.x) * scale, cy - (e.clientY - drag.y) * scale);
    drag = { id: e.pointerId, x: e.clientX, y: e.clientY };
  }
  function up(e: PointerEvent) {
    if (drag?.id === e.pointerId) drag = null;
  }
  function wheel(e: WheelEvent) {
    e.preventDefault();
    setZoom(zoom * Math.exp(-e.deltaY * (e.deltaMode === 1 ? 0.05 : 0.002)));
  }
  function key(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const step = side * (e.shiftKey ? 0.1 : 0.02);
    // The picture follows the arrow, like when it is dragged.
    if (e.key === "ArrowLeft") moveTo(cx + step, cy);
    else if (e.key === "ArrowRight") moveTo(cx - step, cy);
    else if (e.key === "ArrowUp") moveTo(cx, cy + step);
    else if (e.key === "ArrowDown") moveTo(cx, cy - step);
    else if (e.key === "+" || e.key === "=") setZoom(zoom * 1.1);
    else if (e.key === "-") setZoom(zoom / 1.1);
    else return;
    e.preventDefault();
  }

  function render(): Promise<Blob> {
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = OUTPUT;
    const ctx = canvas.getContext("2d")!;
    ctx.fillStyle = "#fff"; // JPEG has no transparency
    ctx.fillRect(0, 0, OUTPUT, OUTPUT);
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(image!, cx - side / 2, cy - side / 2, side, side, 0, 0, OUTPUT, OUTPUT);
    return new Promise((resolve, reject) => canvas.toBlob((b) => (b ? resolve(b) : reject(new Error("no image"))), "image/jpeg", 0.9));
  }

  async function save() {
    busy = true;
    failed = false;
    try {
      session.user = await api.setAvatar(await render());
      onclose();
    } catch {
      failed = true;
    }
    busy = false;
  }
</script>

<Modal title={m.avatar_title()} width={420} {onclose}>
  {#if unreadable}
    <p class="note" role="alert">{m.avatar_unreadable()}</p>
  {:else}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (the picture is moved with pointer and keys) -->
    <div class="stage" role="application" tabindex="0" aria-label={m.avatar_area()} onpointerdown={down} onpointermove={move} onpointerup={up} onpointercancel={up} onwheel={wheel} onkeydown={key}>
      {#if image}
        <img
          {src}
          alt=""
          draggable="false"
          style:width="{(image.naturalWidth / side) * 100}%"
          style:height="{(image.naturalHeight / side) * 100}%"
          style:left="{(0.5 - cx / side) * 100}%"
          style:top="{(0.5 - cy / side) * 100}%"
        />
      {/if}
    </div>
    <p class="muted hint">{m.avatar_hint()}</p>
    <label>
      <span>{m.avatar_zoom()}</span>
      <input type="range" min="1" max={MAX_ZOOM} step="0.01" value={zoom} disabled={!image} oninput={(e) => setZoom(Number(e.currentTarget.value))} />
    </label>
    {#if failed}<p class="note" role="alert">{m.avatar_upload_failed()}</p>{/if}
  {/if}

  {#snippet footer()}
    <button type="button" class="btn cancel" onclick={onclose}>{m.cancel()}</button>
    {#if !unreadable}
      <button type="button" class="btn btn-primary" disabled={!image || busy} onclick={save}>{m.save()}</button>
    {/if}
  {/snippet}
</Modal>

<style>
  p {
    margin: 0;
  }
  .stage {
    position: relative;
    align-self: center;
    flex-shrink: 0;
    width: min(280px, 100%);
    aspect-ratio: 1;
    border-radius: 50%;
    overflow: hidden;
    background: #fff;
    cursor: grab;
    touch-action: none;
    user-select: none;
    -webkit-user-select: none;
  }
  .stage:active {
    cursor: grabbing;
  }
  img {
    position: absolute;
    max-width: none;
    pointer-events: none;
  }
  .hint {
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
