<script lang="ts">
  // Brightness menu of the header and the login page: System, Light or Dark.
  import { tick } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { prefs, type ModeChoice } from "../../lib/prefs.svelte";
  import Icon from "../ui/Icon.svelte";

  const choices = [
    { value: "system", icon: "tv", label: () => m.mode_system() },
    { value: "light", icon: "sun", label: () => m.mode_light() },
    { value: "dark", icon: "moon", label: () => m.mode_dark() },
  ] as const;

  let open = $state(false);
  let root: HTMLDivElement;
  let trigger: HTMLButtonElement;
  let menu = $state<HTMLDivElement>();

  const current = $derived(choices.find((c) => c.value === prefs.modeChoice)!);
  const name = $derived(`${m.mode_label()}: ${current.label()}`);

  async function toggle() {
    open = !open;
    if (!open) return;
    await tick();
    // Safari doesn't focus clicked buttons; with the focus inside, Escape works there too.
    menu?.querySelector<HTMLElement>('[aria-checked="true"]')?.focus({ preventScroll: true });
  }

  function hide(refocus = false) {
    open = false;
    if (refocus) trigger.focus({ preventScroll: true });
  }

  function pick(choice: ModeChoice) {
    prefs.setMode(choice);
    hide(true);
  }

  $effect(() => {
    if (!open) return;
    const outside = (e: PointerEvent) => {
      if (!root.contains(e.target as Node)) hide();
    };
    document.addEventListener("pointerdown", outside, true);
    return () => document.removeEventListener("pointerdown", outside, true);
  });

  function onkeydown(e: KeyboardEvent) {
    if (!open || e.key !== "Escape") return;
    e.preventDefault();
    e.stopPropagation();
    hide(true);
  }

  function onfocusout(e: FocusEvent) {
    // Without a related target (Safari doesn't focus clicked buttons) the outside-click handler decides.
    if (e.relatedTarget && !root.contains(e.relatedTarget as Node)) hide();
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions (focus and key handling only) -->
<div class="mode-menu" bind:this={root} {onfocusout} {onkeydown}>
  <button
    bind:this={trigger}
    type="button"
    class="icon-btn"
    aria-label={name}
    aria-haspopup="menu"
    aria-expanded={open}
    title={name}
    onclick={toggle}
  >
    <Icon name={current.icon} />
  </button>
  {#if open}
    <div bind:this={menu} class="menu card" role="menu" aria-label={m.mode_label()}>
      {#each choices as c (c.value)}
        <button role="menuitemradio" aria-checked={c === current} type="button" onclick={() => pick(c.value)}>
          <Icon name={c.icon} />{c.label()}
          {#if c === current}<span class="check"><Icon name="check" /></span>{/if}
        </button>
      {/each}
    </div>
  {/if}
</div>

<style>
  .mode-menu {
    position: relative;
  }
  .menu {
    position: absolute;
    right: 0;
    top: 52px;
    width: 180px;
    padding: 8px;
    display: flex;
    flex-direction: column;
    z-index: 30;
  }
  .menu button {
    display: flex;
    align-items: center;
    gap: 12px;
    height: 44px;
    padding: 0 12px;
    border: 0;
    border-radius: 12px;
    background: transparent;
    font-size: 15px;
    text-align: left;
  }
  .menu button[aria-checked="true"] {
    font-weight: 600;
  }
  .menu button:hover,
  .menu button:focus-visible {
    background: var(--fj-tint);
  }
  .check {
    display: flex;
    margin-left: auto;
  }
</style>
