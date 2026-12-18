<script lang="ts">
  // Custom dropdown replacing the native select element. The list lives in the top layer
  // (Popover API), so neither modal dialogs nor scrolling containers clip it.
  import { tick } from "svelte";
  import Icon from "./Icon.svelte";

  let {
    value = $bindable(""),
    options,
    onchange,
    disabled = false,
    label,
    id,
    class: klass = "",
  }: {
    value?: string;
    options: { value: string; label: string }[];
    onchange?: (value: string) => void;
    disabled?: boolean;
    /** Accessible name; needed when no <label> wraps the select. */
    label?: string;
    id?: string;
    class?: string;
  } = $props();

  const uid = `fjs-${Math.random().toString(36).slice(2, 8)}`;
  let open = $state(false);
  let active = $state(0);
  let trigger: HTMLButtonElement;
  let list: HTMLDivElement;

  const selected = $derived(options.find((o) => o.value === value));
  const MAX_H = 300;
  const GAP = 4;
  const EDGE = 8;

  function place() {
    if (!open || !list) return;
    const r = trigger.getBoundingClientRect();
    list.style.minWidth = `${r.width}px`;
    list.style.maxHeight = `${MAX_H}px`;
    const h = Math.min(list.scrollHeight, MAX_H);
    const below = window.innerHeight - r.bottom - GAP - EDGE;
    const above = r.top - GAP - EDGE;
    const flip = below < h && above > below;
    const room = Math.max(120, flip ? above : below);
    const mh = Math.min(MAX_H, room);
    list.style.maxHeight = `${mh}px`;
    const used = Math.min(h, mh);
    list.style.top = `${flip ? r.top - GAP - used : r.bottom + GAP}px`;
    const w = list.offsetWidth;
    list.style.left = `${Math.max(EDGE, Math.min(r.left, window.innerWidth - w - EDGE))}px`;
  }

  async function show() {
    if (disabled || open) return;
    active = Math.max(0, options.findIndex((o) => o.value === value));
    open = true;
    await tick();
    list.showPopover();
    place();
    list.focus({ preventScroll: true });
    scrollActive();
  }

  function hide(refocus = true) {
    if (!open) return;
    open = false;
    if (list.matches(":popover-open")) list.hidePopover();
    if (refocus) trigger.focus();
  }

  function scrollActive() {
    list?.querySelector(`[data-i="${active}"]`)?.scrollIntoView({ block: "nearest" });
  }

  function pick(i: number) {
    const o = options[i];
    if (!o) return;
    const changed = o.value !== value;
    value = o.value;
    hide();
    if (changed) onchange?.(o.value);
  }

  function move(i: number) {
    if (!options.length) return;
    active = Math.max(0, Math.min(options.length - 1, i));
    scrollActive();
  }

  let typed = "";
  let typedTimer: ReturnType<typeof setTimeout> | undefined;
  function typeahead(ch: string) {
    typed += ch.toLowerCase();
    clearTimeout(typedTimer);
    typedTimer = setTimeout(() => (typed = ""), 600);
    const n = options.length;
    // Same letter repeated cycles through matches; otherwise match the prefix.
    const cycle = typed.length > 1 && [...typed].every((c) => c === typed[0]);
    const prefix = cycle ? typed[0] : typed;
    for (let k = cycle ? 1 : 0; k < n + (cycle ? 1 : 0); k++) {
      const i = (active + k) % n;
      if (options[i].label.toLowerCase().startsWith(prefix)) return move(i);
    }
  }

  function triggerKey(e: KeyboardEvent) {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      show();
    }
  }

  function listKey(e: KeyboardEvent) {
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        move(active + 1);
        break;
      case "ArrowUp":
        e.preventDefault();
        move(active - 1);
        break;
      case "Home":
        e.preventDefault();
        move(0);
        break;
      case "End":
        e.preventDefault();
        move(options.length - 1);
        break;
      case "Enter":
      case " ":
        e.preventDefault();
        pick(active);
        break;
      case "Escape":
        // Keep the surrounding modal dialog open.
        e.preventDefault();
        e.stopPropagation();
        hide();
        break;
      case "Tab":
        hide();
        break;
      default:
        if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) typeahead(e.key);
    }
  }

  $effect(() => {
    if (disabled && open) hide(false);
  });

  $effect(() => {
    if (!open) return;
    const outside = (e: PointerEvent) => {
      const t = e.target as Node;
      if (!list.contains(t) && !trigger.contains(t)) hide(false);
    };
    const move = (e: Event) => {
      if (e.target instanceof Node && list.contains(e.target)) return;
      place();
    };
    document.addEventListener("pointerdown", outside, true);
    window.addEventListener("scroll", move, true);
    window.addEventListener("resize", move);
    return () => {
      document.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("scroll", move, true);
      window.removeEventListener("resize", move);
    };
  });
</script>

<div class="fj-select {klass}">
  <button
    bind:this={trigger}
    type="button"
    class="fj-select-trigger"
    id={id ?? `${uid}-btn`}
    {disabled}
    aria-label={label}
    aria-haspopup="listbox"
    aria-expanded={open}
    aria-controls="{uid}-list"
    onclick={() => (open ? hide() : show())}
    onkeydown={triggerKey}
  >
    <span class="text">{selected?.label ?? ""}</span>
    <span class="chev" class:open><Icon name="chevron" size={18} /></span>
  </button>
  <!-- svelte-ignore a11y_click_events_have_key_events (keys are handled on the listbox) -->
  <div
    bind:this={list}
    id="{uid}-list"
    class="fj-select-list"
    popover="manual"
    role="listbox"
    tabindex="-1"
    aria-label={label}
    aria-activedescendant={open ? `${uid}-o${active}` : undefined}
    onkeydown={listKey}
    onclick={(e) => e.preventDefault()}
  >
    {#each options as o, i (o.value)}
      <!-- svelte-ignore a11y_click_events_have_key_events, a11y_interactive_supports_focus (focus stays on the listbox; aria-activedescendant) -->
      <div
        id="{uid}-o{i}"
        data-i={i}
        class="opt"
        class:active={i === active}
        role="option"
        aria-selected={o.value === value}
        onpointermove={() => (active = i)}
        onclick={() => pick(i)}
      >
        <span class="text">{o.label}</span>
        {#if o.value === value}<Icon name="check" size={18} />{/if}
      </div>
    {/each}
  </div>
</div>

<style>
  .fj-select {
    display: block;
    width: 100%;
    min-width: 0;
  }
  .fj-select-trigger {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    width: 100%;
    height: 44px;
    padding: 0 14px;
    border-radius: 12px;
    border: 1px solid var(--fj-line);
    background: var(--fj-bg);
    color: var(--fj-text);
    font-size: 16px;
    font-weight: 400;
    text-align: left;
    cursor: pointer;
  }
  .fj-select-trigger:focus-visible {
    outline: 2px solid var(--fj-text);
    outline-offset: 0;
    border-color: transparent;
  }
  .fj-select-trigger:disabled {
    color: var(--fj-muted);
    cursor: default;
    opacity: 0.6;
  }
  .text {
    flex: 1 1 auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .chev {
    display: flex;
    flex-shrink: 0;
    color: var(--fj-muted);
    transition: transform 0.15s;
  }
  .chev.open {
    transform: rotate(180deg);
  }
  .fj-select-list {
    position: fixed;
    inset: auto;
    margin: 0;
    box-sizing: border-box;
    max-width: calc(100vw - 16px);
    overflow-y: auto;
    overscroll-behavior: contain;
    padding: 6px;
    border: 0;
    border-radius: var(--fj-radius-card);
    background: var(--fj-surface);
    color: var(--fj-text);
    font-size: 16px;
    box-shadow: 0 16px 40px -16px rgb(0 0 0 / 0.35);
  }
  .fj-select-list:focus {
    outline: none;
  }
  .opt {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 44px;
    padding: 0 12px;
    border-radius: 12px;
    cursor: pointer;
    user-select: none;
    -webkit-user-select: none;
  }
  .opt .text {
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .opt.active {
    background: var(--fj-tint);
  }
  .opt[aria-selected="true"] {
    background: var(--fj-tint);
    font-weight: 600;
  }
  @media (prefers-reduced-motion: reduce) {
    .chev {
      transition: none;
    }
  }
</style>
