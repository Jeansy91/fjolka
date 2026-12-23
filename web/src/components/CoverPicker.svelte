<script lang="ts">
  // Admin dialog to choose an album's cover: an own picture to upload, the
  // cover from the music folder and the online sources (covers without the logo first),
  // or "Automatic". Every source is asked on its own, so a slow or failing one
  // doesn't hide the rest.
  import { onMount } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, ApiError, type CoverCandidate, type CoverCandidates, type CoverSource } from "../lib/api";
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
    /** Kept for callers that still pass it; the server says per source whether a release group is needed. */
    hasRelease?: boolean;
    onclose: () => void;
    onchanged: (change: { coverRev: number; hasCover: boolean }) => void;
  } = $props();

  /** The order of the sections. */
  const SOURCES: CoverSource[] = ["upload", "local", "caa", "apple", "fanart"];
  const UPLOAD_TYPES = ["image/jpeg", "image/png", "image/webp"];
  const UPLOAD_MAX = 20 * 1024 * 1024;

  type Section = { status: "loading" | "done" | "error"; data?: CoverCandidates; code?: string; detail?: string };

  let dialog: HTMLDialogElement;
  let sections = $state<Record<CoverSource, Section>>({
    upload: { status: "loading" },
    local: { status: "loading" },
    caa: { status: "loading" },
    apple: { status: "loading" },
    fanart: { status: "loading" },
  });
  let busy = $state(false);
  /** Preview state by preview URL: absent while loading. */
  let previews = $state<Record<string, "ok" | "error">>({});
  const controllers: Partial<Record<CoverSource, AbortController>> = {};

  function load(source: CoverSource) {
    controllers[source]?.abort();
    const ctrl = new AbortController();
    controllers[source] = ctrl;
    sections[source] = { status: "loading" };
    api
      .coverCandidates(albumId, source, ctrl.signal)
      .then((data) => (sections[source] = { status: "done", data }))
      .catch((e) => {
        if (e?.name === "AbortError") return;
        const detail = e instanceof ApiError ? e.data?.detail : undefined;
        sections[source] = { status: "error", code: e instanceof ApiError ? e.code : undefined, detail: typeof detail === "string" ? detail : undefined };
      });
  }

  let maxSize = $state(0);
  onMount(() => {
    dialog.showModal();
    for (const s of SOURCES) load(s);
    api.artworkSettings().then((a) => (maxSize = a.maxSize)).catch(() => {});
    return () => {
      for (const c of Object.values(controllers)) c?.abort();
    };
  });

  const sourceName = (s: CoverSource) =>
    s === "upload"
      ? m.cover_source_upload()
      : s === "local"
      ? m.cover_source_local()
      : s === "caa"
        ? m.cover_source_caa()
        : s === "apple"
          ? m.cover_source_apple()
          : m.cover_source_fanart();

  function caption(c: CoverCandidate): string {
    const place = [c.country, c.date?.slice(0, 4)].filter(Boolean).join(" ");
    return [sourceName(c.source), place].filter(Boolean).join(" · ");
  }

  function changed(change: { coverRev: number; hasCover: boolean }) {
    covers.set(albumId, change.coverRev);
    onchanged(change);
    toast.show(m.cover_saved());
    dialog.close();
  }

  async function choose(pick: { candidate: string } | { source: "local" | "auto" }) {
    if (busy) return;
    busy = true;
    try {
      changed(await api.setCover(albumId, pick));
    } catch {
      toast.show(m.cover_save_failed());
      busy = false;
    }
  }

  let fileInput: HTMLInputElement;
  let uploading = $state(false);
  let uploadError = $state("");
  let dragging = $state(false);

  async function upload(file: File | undefined) {
    if (!file || busy) return;
    // The server decides by content; this only saves a useless transfer.
    uploadError = file.type && !UPLOAD_TYPES.includes(file.type) ? m.cover_upload_type() : file.size > UPLOAD_MAX ? m.cover_upload_too_large() : "";
    if (uploadError) return;
    busy = uploading = true;
    try {
      changed(await api.uploadCover(albumId, file));
    } catch (e) {
      const code = e instanceof ApiError ? e.code : undefined;
      uploadError =
        code === "unsupported_image" ? m.cover_upload_type() : code === "image_too_large" ? m.cover_upload_too_large() : m.cover_upload_failed();
      busy = uploading = false;
    }
  }

  function picked(e: Event & { currentTarget: HTMLInputElement }) {
    const file = e.currentTarget.files?.[0];
    e.currentTarget.value = ""; // the same file can be picked again
    upload(file);
  }

  // A file dropped next to the drop area must not make the browser leave the app.
  function ignoreFiles(e: DragEvent) {
    if (!e.dataTransfer?.types.includes("Files")) return;
    e.preventDefault();
    if (e.type === "dragover") e.dataTransfer.dropEffect = "none";
  }

  function dragOver(e: DragEvent) {
    if (!e.dataTransfer?.types.includes("Files")) return;
    e.preventDefault();
    e.stopPropagation();
    e.dataTransfer.dropEffect = busy ? "none" : "copy";
    dragging = !busy;
  }

  function drop(e: DragEvent) {
    e.preventDefault();
    e.stopPropagation();
    dragging = false;
    upload(e.dataTransfer?.files[0]);
  }

  // What the first answer says about the album and the server.
  const meta = $derived(SOURCES.map((s) => sections[s].data).find((d) => d !== undefined));
  const offline = $derived(meta !== undefined && !meta.online);

  function visible(s: CoverSource): boolean {
    if (s === "upload") return false; // has its own section on top
    if (s === "local") return true;
    if (offline) return false;
    const sec = sections[s];
    if (s === "fanart") return sec.status === "error" || (meta?.fanart ?? false);
    if (s === "apple") return meta ? meta.apple : true;
    return true;
  }

  const shown = $derived(SOURCES.filter(visible));
  const searching = $derived(shown.filter((s) => s !== "local" && sections[s].status === "loading").map(sourceName));
  const uploaded = $derived(sections.upload.data?.candidates ?? []);

  function errorText(code: string | undefined): string {
    return code === "musicbrainz_busy" ? m.cover_busy() : m.cover_lookup_failed();
  }

  function reasonText(reason: string): string {
    return reason === "no_release_group" ? m.cover_no_group() : reason === "offline" ? m.cover_offline() : "";
  }

  const count = (n: number) => (n === 1 ? m.cover_count_one() : m.cover_count_other({ count: String(n) }));

  // Close when the backdrop is clicked.
  function backdrop(e: MouseEvent) {
    if (e.target === dialog) dialog.close();
  }

  // An image that was cached may be complete before the load handler is attached.
  function track(id: string) {
    return (img: HTMLImageElement) => {
      if (img.complete && img.naturalWidth > 0) previews[id] = "ok";
    };
  }
</script>

{#snippet tile(c: CoverCandidate)}
  {@const text = caption(c)}
  <li>
    <button
      type="button"
      class="pick"
      class:current={c.current}
      aria-pressed={c.current}
      aria-label={m.cover_pick({ caption: text })}
      disabled={busy}
      onclick={() => choose(c.source === "local" ? { source: "local" } : { candidate: c.id })}
    >
      <span class="art" class:ph={!previews[c.previewUrl]}>
        {#if previews[c.previewUrl] === "error"}
          <span class="missing muted">{m.cover_preview_missing()}</span>
        {:else}
          <img
            src={c.previewUrl}
            alt=""
            class:on={previews[c.previewUrl] === "ok"}
            loading="lazy"
            decoding="async"
            onload={() => (previews[c.previewUrl] = "ok")}
            onerror={() => (previews[c.previewUrl] = "error")}
            {@attach track(c.previewUrl)}
          />
        {/if}
        {#if c.clean === true}<span class="badge clean">{m.cover_badge_clean()}</span>{/if}
        {#if c.clean === false}<span class="badge explicit">{m.cover_badge_explicit()}</span>{/if}
        {#if c.current}<span class="badge now">{m.cover_current()}</span>{/if}
      </span>
      <span class="cap">{text}</span>
      {#if c.disambiguation}<span class="cap muted">{c.disambiguation}</span>{/if}
      {#if c.width && c.height}<span class="cap muted num">{m.cover_size({ width: String(c.width), height: String(c.height) })}</span>{/if}
      {#if c.savedWidth && c.savedHeight}<span class="cap muted num">{m.cover_saved_as({ width: String(c.savedWidth), height: String(c.savedHeight) })}</span>{/if}
    </button>
  </li>
{/snippet}

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions (Escape closes a modal dialog natively) -->
<dialog bind:this={dialog} class="picker card sheet" aria-labelledby="cover-picker-title" onclose={onclose} onclick={backdrop} ondragover={ignoreFiles} ondrop={ignoreFiles}>
  <header>
    <div>
      <h2 id="cover-picker-title">{m.cover_picker_title()}</h2>
      <p class="muted album">{title}</p>
    </div>
    <button type="button" class="close" aria-label={m.cover_close()} onclick={() => dialog.close()}><Icon name="close" /></button>
  </header>

  <div class="body">
    <p class="muted hint">
      {m.cover_picker_hint()}
      {#if maxSize > 0}{m.cover_picker_max({ px: String(maxSize) })}{/if}
    </p>

    <div class="progress muted" class:on={searching.length > 0} role="status" aria-live="polite">
      {#if searching.length}
        <span class="spinner" aria-hidden="true"></span>
        <span>{m.cover_progress({ sources: searching.join(", ") })}</span>
      {/if}
    </div>

    <button type="button" class="auto" class:on={meta?.mode === "auto"} aria-pressed={meta?.mode === "auto"} disabled={busy || !meta} onclick={() => choose({ source: "auto" })}>
      <strong>{m.cover_auto()}</strong>
      <span class="muted">{m.cover_auto_hint()}</span>
    </button>

    <section class="source" aria-labelledby="cover-src-upload" aria-busy={uploading}>
      <div class="sec-head">
        <h3 id="cover-src-upload">{sourceName("upload")}</h3>
      </div>
      <input bind:this={fileInput} type="file" accept={UPLOAD_TYPES.join(",")} hidden onchange={picked} />
      <button
        type="button"
        class="drop"
        class:over={dragging}
        disabled={busy}
        onclick={() => fileInput.click()}
        ondragenter={dragOver}
        ondragover={dragOver}
        ondragleave={() => (dragging = false)}
        ondrop={drop}
      >
        {#if uploading}
          <span class="spinner" aria-hidden="true"></span>
          <strong>{m.cover_uploading()}</strong>
        {:else}
          <strong>{m.cover_upload_button()}</strong>
          <span class="muted">{m.cover_upload_hint()}</span>
        {/if}
      </button>
      {#if uploadError}<p class="note error" role="alert">{uploadError}</p>{/if}
      {#if uploaded.length}
        <ul class="grid">
          {#each uploaded as c (c.id)}
            {@render tile(c)}
          {/each}
        </ul>
      {/if}
    </section>

    {#if offline}<p class="note" role="status">{m.cover_offline()}</p>{/if}

    {#each shown as source (source)}
      {@const sec = sections[source]}
      {@const list = sec.data?.candidates ?? []}
      {@const unavailable = sec.data && !sec.data.available}
      <section class="source" aria-labelledby="cover-src-{source}" aria-busy={sec.status === "loading"}>
        <div class="sec-head">
          <h3 id="cover-src-{source}">{sourceName(source)}</h3>
          <span class="status muted">
            {#if sec.status === "loading"}
              <span class="spinner" aria-hidden="true"></span>{m.cover_searching()}
            {:else if sec.status === "done" && !unavailable && list.length > 0}
              {count(list.length)}
            {/if}
          </span>
        </div>

        {#if sec.status === "error"}
          <div class="fail" role="alert">
            <span class="why">
              <span>{errorText(sec.code)}</span>
              {#if sec.detail && sec.code !== "musicbrainz_busy"}<small class="muted">{sec.detail}</small>{/if}
            </span>
            <button type="button" class="retry" onclick={() => load(source)}>{m.cover_retry()}</button>
          </div>
        {:else if sec.status === "loading"}
          <ul class="grid" aria-hidden="true">
            {#each [0, 1, 2, 3] as n (n)}
              <li class="skeleton">
                <span class="art ph"></span>
                <span class="bar ph"></span>
                <span class="bar short ph"></span>
              </li>
            {/each}
          </ul>
        {:else if unavailable}
          <p class="muted line">{reasonText(sec.data?.reason ?? "")}</p>
        {:else if list.length === 0}
          <p class="muted line">{m.cover_nothing()}</p>
        {:else}
          <ul class="grid">
            {#each list as c (c.id)}
              {@render tile(c)}
            {/each}
          </ul>
        {/if}
      </section>
    {/each}
  </div>
</dialog>

<style>
  .picker {
    padding: 0;
    border: 0;
    color: var(--fj-text);
    width: min(780px, calc(100vw - 32px));
    max-height: min(86dvh, 900px);
    flex-direction: column;
    overflow: hidden;
  }
  .picker[open] {
    display: flex;
  }
  .picker::backdrop {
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
    padding: 4px 24px 24px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .body > * {
    flex-shrink: 0;
  }
  .hint,
  .body > p {
    margin: 0;
  }
  .progress {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 14px;
  }
  /* The live region stays in the page when empty, without taking room. */
  .progress:not(.on) {
    margin-top: -14px;
  }
  .spinner {
    width: 14px;
    height: 14px;
    border-radius: 50%;
    border: 2px solid var(--fj-track);
    border-top-color: var(--fj-text);
    animation: spin 0.9s linear infinite;
    flex-shrink: 0;
    display: inline-block;
    vertical-align: -2px;
    margin-right: 6px;
  }
  .progress .spinner {
    margin-right: 0;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .source {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .sec-head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 12px;
  }
  h3 {
    font-size: 17px;
    font-weight: 700;
    margin: 0;
  }
  .status {
    font-size: 13px;
    white-space: nowrap;
  }
  .line {
    margin: 0;
    font-size: 14px;
  }
  .fail {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px 12px;
    background: var(--fj-tint);
    padding: 8px 8px 8px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .why {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .why small {
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  .retry {
    min-height: 36px;
    padding: 0 16px;
    border: 0;
    border-radius: 18px;
    background: var(--fj-surface);
    color: var(--fj-text);
    font-size: 14px;
    font-weight: 600;
  }
  .retry:hover,
  .retry:focus-visible {
    background: var(--fj-bg);
  }
  .note {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .auto {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    min-height: 56px;
    padding: 10px 18px;
    border: 0;
    border-radius: 16px;
    background: var(--fj-bg);
    text-align: left;
    color: var(--fj-text);
  }
  .auto.on {
    background: var(--fj-tint);
  }
  /* The drop area: a flat fill, no outline. */
  .drop {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 2px;
    min-height: 88px;
    padding: 14px 18px;
    border: 0;
    border-radius: 16px;
    background: var(--fj-bg);
    color: var(--fj-text);
    text-align: center;
  }
  .drop span {
    font-size: 14px;
  }
  .drop:hover:not(:disabled),
  .drop:focus-visible,
  .drop.over {
    background: var(--fj-tint);
  }
  /* Children would otherwise end the drag-over state. */
  .drop > * {
    pointer-events: none;
  }
  .drop .spinner {
    margin: 0 0 4px;
  }
  .note.error {
    margin: 0;
  }
  .auto:disabled,
  .drop:disabled,
  .pick:disabled {
    opacity: 0.6;
  }
  .grid {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 16px 14px;
  }
  .pick {
    width: 100%;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    padding: 6px;
    border: 0;
    border-radius: 18px;
    background: transparent;
    color: var(--fj-text);
    text-align: left;
  }
  .pick:hover,
  .pick:focus-visible {
    background: var(--fj-bg);
  }
  /* The current cover: flat tint fill (plus the "Current" badge), no outline. */
  .pick.current,
  .pick.current:hover,
  .pick.current:focus-visible {
    background: var(--fj-tint);
  }
  .pick.current .cap:first-of-type {
    font-weight: 600;
  }
  .art {
    position: relative;
    width: 100%;
    aspect-ratio: 1 / 1;
    border-radius: var(--fj-radius-cover);
    overflow: hidden;
    background: var(--fj-track);
    margin-bottom: 6px;
  }
  .art img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
    opacity: 0;
    transition: opacity 0.2s;
  }
  .art img.on {
    opacity: 1;
  }
  .missing {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 12px;
    text-align: center;
    font-size: 13px;
  }
  /* Flat placeholder with a soft light sweep while something loads. */
  .ph {
    position: relative;
    overflow: hidden;
    background: var(--fj-track);
  }
  .ph::after {
    content: "";
    position: absolute;
    inset: 0;
    background: linear-gradient(90deg, transparent, color-mix(in srgb, var(--fj-text) 9%, transparent), transparent);
    transform: translateX(-100%);
    animation: shimmer 1.4s ease-in-out infinite;
    pointer-events: none;
  }
  @keyframes shimmer {
    to {
      transform: translateX(100%);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .ph::after {
      animation: none;
      display: none;
    }
    .spinner {
      animation: none;
    }
  }
  .skeleton {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 6px;
  }
  .skeleton .art {
    margin-bottom: 2px;
  }
  .bar {
    display: block;
    height: 12px;
    width: 80%;
    border-radius: 6px;
  }
  .bar.short {
    width: 50%;
  }
  .badge {
    position: absolute;
    left: 8px;
    padding: 2px 9px;
    border-radius: 11px;
    font-size: 12px;
    font-weight: 700;
    line-height: 18px;
  }
  .badge.clean {
    top: 8px;
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .badge.explicit {
    top: 8px;
    background: var(--fj-surface);
    color: var(--fj-text);
  }
  .badge.now {
    bottom: 8px;
    background: var(--fj-text);
    color: var(--fj-bg);
  }
  .cap {
    font-size: 13px;
    line-height: 1.35;
    overflow-wrap: anywhere;
  }
  @media (max-width: 720px) {
    /* A sheet from the bottom edge. */
    .picker {
      width: 100%;
      max-width: none;
      max-height: 92dvh;
      margin: auto 0 0;
      border-radius: 24px 24px 0 0;
    }
    header {
      padding: 14px 8px 4px 20px;
    }
    .body {
      padding: 4px 16px calc(20px + env(safe-area-inset-bottom));
    }
    .grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 12px 10px;
    }
  }
</style>
