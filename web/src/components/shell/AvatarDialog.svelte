<script lang="ts">
  // Choose the part of a picture that becomes the profile picture: drag and zoom it in a round
  // preview. What is uploaded is a 512 px JPEG of the square around the circle.
  import { onMount } from "svelte";
  import { api } from "../../lib/api";
  import { m } from "../../lib/paraglide/messages.js";
  import { session } from "../../lib/session.svelte";
  import { MAX_ZOOM } from "../../lib/squareCrop";
  import { SquareCrop } from "../../lib/squareCrop.svelte";
  import Modal from "../ui/Modal.svelte";

  let { file, onclose }: { file: File; onclose: () => void } = $props();

  const OUTPUT = 512;

  let src = $state("");
  let image = $state<HTMLImageElement | null>(null);
  let unreadable = $state(false);
  let busy = $state(false);
  let failed = $state(false);

  const crop = new SquareCrop();
  const place = $derived(crop.placement);

  onMount(() => {
    const url = URL.createObjectURL(file);
    const img = new Image();
    img.src = url;
    img.decode().then(
      () => {
        if (!img.naturalWidth || !img.naturalHeight) return void (unreadable = true);
        src = url;
        crop.load(img.naturalWidth, img.naturalHeight);
        image = img;
      },
      () => (unreadable = true),
    );
    return () => URL.revokeObjectURL(url);
  });

  function render(): Promise<Blob> {
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = OUTPUT;
    const ctx = canvas.getContext("2d")!;
    ctx.fillStyle = "#fff"; // JPEG has no transparency
    ctx.fillRect(0, 0, OUTPUT, OUTPUT);
    ctx.imageSmoothingQuality = "high";
    const { cx, cy, side } = crop;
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
    <div class="stage" role="application" tabindex="0" aria-label={m.avatar_area()} onpointerdown={crop.down} onpointermove={crop.move} onpointerup={crop.up} onpointercancel={crop.up} onwheel={crop.wheel} onkeydown={crop.key}>
      {#if image}
        <img
          {src}
          alt=""
          draggable="false"
          style:width="{place.width}%"
          style:height="{place.height}%"
          style:left="{place.left}%"
          style:top="{place.top}%"
        />
      {/if}
    </div>
    <p class="muted hint">{m.avatar_hint()}</p>
    <label>
      <span>{m.avatar_zoom()}</span>
      <input type="range" min="1" max={MAX_ZOOM} step="0.01" value={crop.zoom} disabled={!image} oninput={(e) => crop.setZoom(Number(e.currentTarget.value))} />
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
