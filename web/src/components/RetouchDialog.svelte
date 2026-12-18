<script lang="ts">
  // Admin dialog to remove the Parental Advisory logo from one album's cover.
  // Step 1: the detected frame can be moved, resized or redrawn on the cover.
  // Step 2: a preview is rendered and compared with the original (divider
  // slider, zoom on the logo). Nothing changes until "Apply"; the original is
  // always kept and can be restored from the album menu.
  import { onMount } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, ApiError, type RetouchBox, type RetouchProposal } from "../lib/api";
  import { covers } from "../lib/covers.svelte";
  import { toast } from "../lib/toast.svelte";
  import Icon from "./Icon.svelte";

  let {
    albumId,
    title,
    onclose,
    onchanged,
  }: {
    albumId: number;
    title: string;
    onclose: () => void;
    /** Called after the logo was removed ("applied") or the proposal dropped ("discarded"). */
    onchanged: (change: { kind: "applied" | "discarded"; coverRev: number }) => void;
  } = $props();

  type Busy = "detect" | "render" | "accept" | "reject" | null;
  type Pt = { x: number; y: number };
  type Drag =
    | { mode: "move"; start: Pt; orig: RetouchBox }
    | { mode: "corner"; anchor: Pt }
    | { mode: "draw"; start: Pt }
    | { mode: "divider" };

  const MIN = 8; // smallest frame side in cover pixels

  let dialog: HTMLDialogElement;
  let stage = $state<HTMLDivElement>();
  let proposal = $state<RetouchProposal | null>(null);
  let failed = $state(false);
  let nat = $state<{ w: number; h: number } | null>(null);
  let box = $state<RetouchBox | null>(null);
  let step = $state<"edit" | "compare">("edit");
  let busy = $state<Busy>(null);
  let msg = $state("");
  let pos = $state(50); // divider position in percent
  let zoom = $state<1 | 2 | 4>(1);
  let drag: Drag | null = null;
  let ctrl: AbortController | null = null;

  const coverSrc = $derived(proposal ? `/api/albums/${albumId}/cover?v=${proposal.rev}` : "");
  const stageRatio = $derived(nat ? nat.w / nat.h : 1);

  onMount(() => {
    dialog.showModal();
    ctrl = new AbortController();
    const signal = ctrl.signal;
    api
      .albumRetouch(albumId, signal)
      .then(async (p) => {
        proposal = p;
        box = p.box ?? null;
        if (p.status === "ready" && p.imageUrl) {
          step = "compare";
        } else if (p.status === "none") {
          msg = m.retouch_not_found();
        } else if (!p.box && !p.retouched) {
          await detect();
        }
      })
      .catch((e) => {
        if (e.name !== "AbortError") failed = true;
      });
    return () => ctrl?.abort();
  });

  function errText(e: unknown): string {
    if (e instanceof ApiError) {
      if (e.status === 409) return m.retouch_err_changed();
      if (e.status === 422) return m.retouch_err_box();
      if (e.status === 502 || e.status === 503) return m.retouch_err_service();
    }
    return m.retouch_err_generic();
  }

  const aborted = (e: unknown) => e instanceof DOMException && e.name === "AbortError";

  async function detect() {
    if (busy) return;
    busy = "detect";
    msg = "";
    try {
      const p = await api.retouchDetect(albumId, ctrl?.signal);
      proposal = p;
      box = p.box ?? box;
      if (!p.box) msg = m.retouch_not_found();
    } catch (e) {
      if (!aborted(e)) msg = errText(e);
    } finally {
      busy = null;
    }
  }

  async function preview() {
    if (busy || !box || !nat) return;
    busy = "render";
    msg = "";
    try {
      const p = await api.retouchRender(albumId, fit(box), ctrl?.signal);
      proposal = p;
      box = p.box ?? box;
      pos = 50;
      step = "compare";
    } catch (e) {
      if (!aborted(e)) msg = errText(e);
    } finally {
      busy = null;
    }
  }

  async function apply() {
    if (busy) return;
    busy = "accept";
    msg = "";
    try {
      const p = await api.retouchAccept(albumId);
      covers.set(albumId, p.rev);
      onchanged({ kind: "applied", coverRev: p.rev });
      toast.show(m.retouch_applied());
      dialog.close();
    } catch (e) {
      msg = errText(e);
      busy = null;
    }
  }

  async function discard() {
    if (busy) return;
    busy = "reject";
    msg = "";
    try {
      await api.retouchReject(albumId);
      onchanged({ kind: "discarded", coverRev: proposal?.rev ?? 0 });
      toast.show(m.retouch_discarded());
      dialog.close();
    } catch (e) {
      msg = errText(e);
      busy = null;
    }
  }

  // --- frame geometry (cover pixels) ---------------------------------------

  const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));

  /** The frame inside the image, as whole pixels. */
  function fit(b: RetouchBox): RetouchBox {
    const w = nat!.w;
    const h = nat!.h;
    const x = clamp(Math.round(b.x), 0, w - 1);
    const y = clamp(Math.round(b.y), 0, h - 1);
    return { x, y, w: clamp(Math.round(b.w), 1, w - x), h: clamp(Math.round(b.h), 1, h - y) };
  }

  function point(e: PointerEvent): Pt {
    const r = stage!.getBoundingClientRect();
    return {
      x: clamp(((e.clientX - r.left) / r.width) * nat!.w, 0, nat!.w),
      y: clamp(((e.clientY - r.top) / r.height) * nat!.h, 0, nat!.h),
    };
  }

  function between(a: Pt, b: Pt): RetouchBox {
    return { x: Math.min(a.x, b.x), y: Math.min(a.y, b.y), w: Math.abs(a.x - b.x), h: Math.abs(a.y - b.y) };
  }

  function down(e: PointerEvent) {
    if (!nat || busy || !stage || e.button > 0) return;
    const p = point(e);
    const handle = (e.target as HTMLElement).closest<HTMLElement>("[data-handle]")?.dataset.handle;
    if (step === "compare") {
      drag = { mode: "divider" };
      pos = clamp((p.x / nat.w) * 100, 0, 100);
    } else if (box && handle && handle !== "body") {
      // The corner opposite to the grabbed one stays where it is.
      const left = handle.includes("w");
      const top = handle.includes("n");
      drag = { mode: "corner", anchor: { x: left ? box.x + box.w : box.x, y: top ? box.y + box.h : box.y } };
    } else if (box && handle === "body") {
      drag = { mode: "move", start: p, orig: { ...box } };
    } else {
      drag = { mode: "draw", start: p };
    }
    stage.setPointerCapture(e.pointerId);
    e.preventDefault();
  }

  function move(e: PointerEvent) {
    if (!drag || !nat) return;
    const p = point(e);
    if (drag.mode === "divider") {
      pos = clamp((p.x / nat.w) * 100, 0, 100);
    } else if (drag.mode === "move") {
      const o = drag.orig;
      box = { ...o, x: clamp(o.x + p.x - drag.start.x, 0, nat.w - o.w), y: clamp(o.y + p.y - drag.start.y, 0, nat.h - o.h) };
    } else {
      const r = between(drag.mode === "corner" ? drag.anchor : drag.start, p);
      if (drag.mode === "corner" || (r.w >= MIN && r.h >= MIN)) box = { ...r, w: Math.max(r.w, MIN), h: Math.max(r.h, MIN) };
    }
  }

  function up() {
    if (drag && box && drag.mode !== "divider") box = fit(box);
    drag = null;
  }

  /** Arrow keys move the frame; with Shift they resize it. */
  function frameKey(e: KeyboardEvent) {
    if (!box || !nat || !e.key.startsWith("Arrow")) return;
    const delta = Math.max(1, Math.round(nat.w / 200)) * (e.altKey ? 5 : 1);
    const dx = e.key === "ArrowLeft" ? -delta : e.key === "ArrowRight" ? delta : 0;
    const dy = e.key === "ArrowUp" ? -delta : e.key === "ArrowDown" ? delta : 0;
    box = e.shiftKey
      ? fit({ ...box, w: Math.max(MIN, box.w + dx), h: Math.max(MIN, box.h + dy) })
      : fit({ ...box, x: clamp(box.x + dx, 0, nat.w - box.w), y: clamp(box.y + dy, 0, nat.h - box.h) });
    e.preventDefault();
  }

  function dividerKey(e: KeyboardEvent) {
    const d = e.key === "ArrowLeft" ? -2 : e.key === "ArrowRight" ? 2 : e.key === "Home" ? -100 : e.key === "End" ? 100 : 0;
    if (!d) return;
    pos = clamp(pos + d, 0, 100);
    e.preventDefault();
  }

  /** The cover's size in pixels, once its image is loaded. */
  function measure(e: Event) {
    const img = e.currentTarget as HTMLImageElement;
    nat = { w: img.naturalWidth, h: img.naturalHeight };
  }

  const pct = (v: number, of: number) => `${(v / of) * 100}%`;

  // Zoom on the logo: scale around the frame's centre, kept inside the image.
  const zoomed = $derived.by(() => {
    if (zoom === 1 || !box || !nat) return { s: 1, tx: 0, ty: 0 };
    const t = (c: number) => clamp(0.5 - zoom * c, 1 - zoom, 0);
    return { s: zoom, tx: t((box.x + box.w / 2) / nat.w), ty: t((box.y + box.h / 2) / nat.h) };
  });
  const zoomStyle = $derived(`transform: translate(${zoomed.tx * 100}%, ${zoomed.ty * 100}%) scale(${zoomed.s})`);

  function backdrop(e: MouseEvent) {
    if (e.target === dialog) dialog.close();
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions (Escape closes a modal dialog natively) -->
<dialog bind:this={dialog} class="retouch card sheet" aria-labelledby="retouch-title" {onclose} onclick={backdrop}>
  <header>
    <div>
      <h2 id="retouch-title">{m.retouch_title()}</h2>
      <p class="muted album">{title}</p>
    </div>
    <button type="button" class="close" aria-label={m.cover_close()} onclick={() => dialog.close()}><Icon name="close" /></button>
  </header>

  <div class="body">
    {#if failed}
      <p class="note" role="alert">{m.retouch_err_generic()}</p>
    {:else if !proposal}
      <p class="muted" role="status">{m.retouch_loading()}</p>
    {:else if proposal.retouched}
      <p class="note" role="status">{m.retouch_note()}</p>
    {:else}
      <p class="muted hint">{step === "edit" ? m.retouch_hint() : m.retouch_compare_hint()}</p>

      <!-- svelte-ignore a11y_no_static_element_interactions (pointer drawing; the frame and the divider have keyboard handlers) -->
      <div
        class="stage"
        class:compare={step === "compare"}
        bind:this={stage}
        style:--ratio={stageRatio}
        onpointerdown={down}
        onpointermove={move}
        onpointerup={up}
        onpointercancel={up}
      >
        {#if step === "edit"}
          <div class="layer">
            <img
              src={coverSrc}
              alt={m.retouch_cover_alt({ title })}
              draggable="false"
              onload={measure}
            />
          </div>
          {#if box && nat}
            <!-- svelte-ignore a11y_no_noninteractive_tabindex (the frame is a focusable group: arrow keys move it) -->
            <div
              class="frame"
              role="group"
              tabindex="0"
              aria-label={m.retouch_box_label()}
              data-handle="body"
              style:left={pct(box.x, nat.w)}
              style:top={pct(box.y, nat.h)}
              style:width={pct(box.w, nat.w)}
              style:height={pct(box.h, nat.h)}
              onkeydown={frameKey}
            >
              {#each ["nw", "ne", "sw", "se"] as h (h)}
                <span class="handle {h}" data-handle={h}></span>
              {/each}
            </div>
          {/if}
        {:else}
          <div class="layer">
            <div class="zoom" style={zoomStyle}><img src={coverSrc} alt={m.retouch_original()} draggable="false" onload={measure} /></div>
          </div>
          <div class="layer" style:clip-path={`inset(0 0 0 ${pos}%)`}>
            <div class="zoom" style={zoomStyle}><img src={proposal.imageUrl} alt={m.retouch_retouched()} draggable="false" /></div>
          </div>
          <span class="tag left">{m.retouch_original()}</span>
          <span class="tag right">{m.retouch_retouched()}</span>
          <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (ARIA slider; arrow keys move the divider) -->
          <div
            class="divider"
            role="slider"
            tabindex="0"
            aria-label={m.retouch_compare_label()}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={Math.round(pos)}
            style:left={`${pos}%`}
            onkeydown={dividerKey}
          >
            <span class="grip" aria-hidden="true"><Icon name="grip" size={16} /></span>
          </div>
        {/if}

        {#if busy === "detect" || busy === "render"}
          <div class="overlay" role="status">
            <span class="spinner" aria-hidden="true"></span>
            <span>{busy === "detect" ? m.retouch_detecting() : m.retouch_rendering()}</span>
          </div>
        {/if}
      </div>

      {#if step === "compare"}
        <div class="zoom-row" role="group" aria-label={m.retouch_zoom()}>
          <span class="muted">{m.retouch_zoom()}</span>
          {#each [1, 2, 4] as z (z)}
            <button type="button" class="chip" aria-pressed={zoom === z} onclick={() => (zoom = z as 1 | 2 | 4)}>{m.retouch_zoom_level({ level: String(z) })}</button>
          {/each}
        </div>
      {/if}

      {#if msg}<p class="note" role="alert">{msg}</p>{/if}
      <p class="muted small">{m.retouch_note()}</p>
    {/if}
  </div>

  {#if proposal && !proposal.retouched}
    <footer>
      {#if step === "edit"}
        <button type="button" class="btn btn-secondary" disabled={!!busy || !nat} onclick={detect}>{m.retouch_detect()}</button>
        <button type="button" class="btn btn-primary" disabled={!!busy || !box} onclick={preview}>{m.retouch_preview()}</button>
      {:else}
        <button type="button" class="btn btn-quiet" disabled={!!busy} onclick={discard}>{m.retouch_discard()}</button>
        <button type="button" class="btn btn-secondary" disabled={!!busy} onclick={() => (step = "edit")}>{m.retouch_adjust()}</button>
        <button type="button" class="btn btn-primary" disabled={!!busy} onclick={apply}>{m.retouch_apply()}</button>
      {/if}
    </footer>
  {/if}
</dialog>

<style>
  .retouch {
    padding: 0;
    border: 0;
    color: var(--fj-text);
    width: min(860px, calc(100vw - 32px));
    max-height: min(94dvh, 980px);
    flex-direction: column;
    overflow: hidden;
  }
  .retouch[open] {
    display: flex;
  }
  .retouch::backdrop {
    background: rgb(0 0 0 / 0.5);
  }
  header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    padding: 20px 20px 8px 24px;
  }
  h2 {
    font-size: 22px;
  }
  .album {
    margin: 2px 0 0;
    overflow-wrap: anywhere;
  }
  .close {
    flex-shrink: 0;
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
  .close:hover {
    background: var(--fj-bg);
    color: var(--fj-text);
  }
  .body {
    overflow-y: auto;
    overscroll-behavior: contain;
    padding: 4px 24px 16px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .body > p {
    margin: 0;
  }
  .small {
    font-size: 13px;
  }
  .note {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  footer {
    display: flex;
    justify-content: flex-end;
    flex-wrap: wrap;
    gap: 10px;
    padding: 12px 24px 20px;
    border-top: 1px solid var(--fj-line);
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
  }
  .btn-quiet:hover:not(:disabled) {
    background: var(--fj-bg);
  }

  /* The cover; a frame or the comparison is drawn on top of it. */
  .stage {
    --max-h: 56dvh;
    position: relative;
    width: min(100%, calc(var(--max-h) * var(--ratio)));
    aspect-ratio: var(--ratio);
    margin: 0 auto;
    border-radius: var(--fj-radius-cover);
    overflow: hidden;
    background: var(--fj-track);
    touch-action: none;
    user-select: none;
    -webkit-user-select: none;
    cursor: crosshair;
  }
  .stage.compare {
    cursor: ew-resize;
  }
  .layer {
    position: absolute;
    inset: 0;
    overflow: hidden;
  }
  .zoom {
    width: 100%;
    height: 100%;
    transform-origin: 0 0;
    transition: transform 0.25s ease;
  }
  .layer img {
    width: 100%;
    height: 100%;
    display: block;
    pointer-events: none;
  }
  .frame {
    position: absolute;
    box-sizing: border-box;
    border: 2px solid var(--fj-block);
    outline: 2px solid rgb(0 0 0 / 0.55);
    background: rgb(255 255 255 / 0.12);
    cursor: move;
    touch-action: none;
  }
  .frame:focus-visible {
    outline: 3px solid var(--fj-text);
    outline-offset: 2px;
  }
  /* Corner grips: a 32 px (44 px on touch screens) hit area around a 14 px dot. */
  .handle {
    position: absolute;
    width: 32px;
    height: 32px;
    cursor: nwse-resize;
    touch-action: none;
  }
  .handle::after {
    content: "";
    position: absolute;
    left: 9px;
    top: 9px;
    width: 14px;
    height: 14px;
    border-radius: 7px;
    background: var(--fj-block);
    box-shadow: 0 0 0 2px rgb(0 0 0 / 0.6);
  }
  .handle.nw {
    left: -16px;
    top: -16px;
  }
  .handle.ne {
    right: -16px;
    top: -16px;
    cursor: nesw-resize;
  }
  .handle.sw {
    left: -16px;
    bottom: -16px;
    cursor: nesw-resize;
  }
  .handle.se {
    right: -16px;
    bottom: -16px;
  }
  @media (pointer: coarse) {
    .handle {
      width: 44px;
      height: 44px;
    }
    .handle::after {
      left: 15px;
      top: 15px;
    }
    .handle.nw {
      left: -22px;
      top: -22px;
    }
    .handle.ne {
      right: -22px;
      top: -22px;
    }
    .handle.sw {
      left: -22px;
      bottom: -22px;
    }
    .handle.se {
      right: -22px;
      bottom: -22px;
    }
  }

  .tag {
    position: absolute;
    top: 10px;
    padding: 2px 10px;
    border-radius: 11px;
    font-size: 12px;
    font-weight: 700;
    line-height: 18px;
    background: var(--fj-surface);
    color: var(--fj-text);
    box-shadow: 0 0 0 1px var(--fj-line);
    pointer-events: none;
  }
  .tag.left {
    left: 10px;
  }
  .tag.right {
    right: 10px;
  }
  .divider {
    position: absolute;
    top: 0;
    bottom: 0;
    width: 44px;
    margin-left: -22px;
    cursor: ew-resize;
    touch-action: none;
  }
  .divider::before {
    content: "";
    position: absolute;
    left: 21px;
    top: 0;
    bottom: 0;
    width: 2px;
    background: #fff;
    box-shadow: 0 0 0 1px rgb(0 0 0 / 0.45);
  }
  .divider:focus-visible {
    outline: none;
  }
  .divider:focus-visible .grip {
    outline: 3px solid var(--fj-text);
    outline-offset: 2px;
  }
  .grip {
    position: absolute;
    left: 6px;
    top: calc(50% - 16px);
    width: 32px;
    height: 32px;
    border-radius: 16px;
    background: #fff;
    color: #10151b;
    box-shadow: 0 0 0 1px rgb(0 0 0 / 0.45);
    display: flex;
    align-items: center;
    justify-content: center;
    transform: rotate(90deg);
  }
  .overlay {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 12px;
    padding: 16px;
    text-align: center;
    background: rgb(0 0 0 / 0.55);
    color: #fff;
    font-size: 14px;
    cursor: progress;
  }
  .spinner {
    width: 28px;
    height: 28px;
    border-radius: 14px;
    border: 3px solid rgb(255 255 255 / 0.35);
    border-top-color: #fff;
    animation: spin 0.9s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .spinner {
      animation-duration: 3s;
    }
    .zoom {
      transition: none;
    }
  }

  .zoom-row {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .chip {
    height: 44px;
    min-width: 56px;
    padding: 0 16px;
    border-radius: 22px;
    border: 0;
    background: var(--fj-bg);
    box-shadow: 0 0 0 1px var(--fj-line);
    color: var(--fj-text);
    font-size: 15px;
  }
  .chip[aria-pressed="true"] {
    box-shadow: 0 0 0 2px var(--fj-text);
    font-weight: 600;
  }

  @media (max-width: 720px) {
    /* A sheet from the bottom edge. */
    .retouch {
      width: 100%;
      max-width: none;
      max-height: 96dvh;
      margin: auto 0 0;
      border-radius: 24px 24px 0 0;
    }
    header {
      padding: 14px 8px 4px 20px;
    }
    .body {
      padding: 4px 16px 12px;
    }
    .stage {
      --max-h: 46dvh;
    }
    footer {
      padding: 12px 16px calc(16px + env(safe-area-inset-bottom));
    }
    footer .btn {
      flex: 1 1 auto;
    }
  }
</style>
