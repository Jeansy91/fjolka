<script lang="ts">
  // The ⋯ button of a row and its menu. A popover, so no card clips it; it opens
  // upwards near the player bar.
  import { tick } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { anchorSpot } from "../../lib/anchor";
  import Icon from "../ui/Icon.svelte";

  let { name, items }: { name: string; items: { label: string; aria: string; onpick: () => void }[] } = $props();

  let open = $state(false);
  let root: HTMLDivElement;
  let trigger: HTMLButtonElement;
  let menu = $state<HTMLDivElement>();

  function place() {
    if (!menu) return;
    menu.style.maxHeight = "none";
    // The player bar at the bottom stays free.
    const player = parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--fj-player-h")) || 0;
    const spot = anchorSpot(
      trigger.getBoundingClientRect(),
      { width: menu.offsetWidth, height: menu.offsetHeight },
      { width: document.documentElement.clientWidth, height: window.innerHeight - player },
    );
    menu.style.left = `${spot.left}px`;
    menu.style.top = `${spot.top}px`;
    menu.style.maxHeight = `${spot.maxHeight}px`;
  }

  const buttons = () => [...(menu?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];

  async function show() {
    open = true;
    await tick();
    if (!menu) return;
    menu.showPopover();
    place();
    buttons()[0]?.focus({ preventScroll: true });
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
    document.addEventListener("pointerdown", outside, true);
    window.addEventListener("scroll", place, true);
    window.addEventListener("resize", place);
    return () => {
      document.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("scroll", place, true);
      window.removeEventListener("resize", place);
    };
  });

  function onkeydown(e: KeyboardEvent) {
    if (!open) return;
    if (e.key === "Escape") {
      e.preventDefault();
      hide(true);
      return;
    }
    if (e.key === "Tab") {
      // Tab then moves on from the button.
      hide(true);
      return;
    }
    const list = buttons();
    const at = list.indexOf(document.activeElement as HTMLElement);
    let to: number;
    if (e.key === "ArrowDown") to = (at + 1) % list.length;
    else if (e.key === "ArrowUp") to = (at <= 0 ? list.length : at) - 1;
    else return;
    e.preventDefault();
    list[to]?.focus();
  }

  function onfocusout(e: FocusEvent) {
    // Without a related target (Safari doesn't focus clicked buttons) the outside-click handler decides.
    if (e.relatedTarget && !root.contains(e.relatedTarget as Node)) hide();
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions (focus and key handling only) -->
<div class="row-menu" bind:this={root} {onfocusout} {onkeydown}>
  <button bind:this={trigger} type="button" class="dots" aria-label={m.more_actions({ name })} aria-haspopup="menu" aria-expanded={open} onclick={() => (open ? hide() : show())}>
    <Icon name="dots" />
  </button>
  {#if open}
    <div bind:this={menu} class="menu card" role="menu" popover="manual">
      {#each items as item (item.label)}
        <button
          role="menuitem"
          type="button"
          aria-label={item.aria}
          onclick={() => {
            hide(true);
            item.onpick();
          }}>{item.label}</button
        >
      {/each}
    </div>
  {/if}
</div>

<style>
  .row-menu {
    flex-shrink: 0;
  }
  .dots {
    position: relative;
    width: 44px;
    height: 38px;
    border: 0;
    border-radius: 19px;
    background: transparent;
    color: var(--fj-text);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  /* A 44 px tall touch target around the 38 px button. */
  .dots::before {
    content: "";
    position: absolute;
    inset: -3px 0;
  }
  .dots:hover,
  .dots[aria-expanded="true"] {
    background: var(--fj-bg);
  }
  .menu {
    position: fixed;
    inset: auto;
    margin: 0;
    border: 0;
    color: var(--fj-text);
    min-width: 220px;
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
    white-space: nowrap;
  }
  .menu button:hover,
  .menu button:focus-visible {
    background: var(--fj-tint);
  }
</style>
