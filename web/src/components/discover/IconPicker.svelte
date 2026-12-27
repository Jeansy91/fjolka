<script lang="ts" module>
  import { m } from "../../lib/paraglide/messages.js";
  import type { ThemeIconName } from "../../lib/themeIcons";

  const labels: Record<ThemeIconName, () => string> = {
    music: m.theme_icon_music,
    headphones: m.theme_icon_headphones,
    radio: m.theme_icon_radio,
    mic: m.theme_icon_mic,
    "mic-vocal": m.theme_icon_mic_vocal,
    guitar: m.theme_icon_guitar,
    "guitar-electric": m.theme_icon_guitar_electric,
    piano: m.theme_icon_piano,
    "keyboard-music": m.theme_icon_keyboard_music,
    drum: m.theme_icon_drum,
    "boom-box": m.theme_icon_boom_box,
    turntable: m.theme_icon_turntable,
    speaker: m.theme_icon_speaker,
    "disc-3": m.theme_icon_disc_3,
    "cassette-tape": m.theme_icon_cassette_tape,
    "audio-waveform": m.theme_icon_audio_waveform,
    "hand-metal": m.theme_icon_hand_metal,
    skull: m.theme_icon_skull,
    zap: m.theme_icon_zap,
    flame: m.theme_icon_flame,
    star: m.theme_icon_star,
    sparkles: m.theme_icon_sparkles,
    heart: m.theme_icon_heart,
    crown: m.theme_icon_crown,
    sun: m.theme_icon_sun,
    moon: m.theme_icon_moon,
    "cloud-rain": m.theme_icon_cloud_rain,
    snowflake: m.theme_icon_snowflake,
    waves: m.theme_icon_waves,
    mountain: m.theme_icon_mountain,
    trees: m.theme_icon_trees,
    "tree-pine": m.theme_icon_tree_pine,
    "tree-palm": m.theme_icon_tree_palm,
    wheat: m.theme_icon_wheat,
    "flower-2": m.theme_icon_flower_2,
    bird: m.theme_icon_bird,
    cat: m.theme_icon_cat,
    ghost: m.theme_icon_ghost,
    coffee: m.theme_icon_coffee,
    beer: m.theme_icon_beer,
    martini: m.theme_icon_martini,
    "party-popper": m.theme_icon_party_popper,
    dumbbell: m.theme_icon_dumbbell,
    bike: m.theme_icon_bike,
    car: m.theme_icon_car,
    rocket: m.theme_icon_rocket,
    globe: m.theme_icon_globe,
    "book-open": m.theme_icon_book_open,
    "gamepad-2": m.theme_icon_gamepad_2,
    clapperboard: m.theme_icon_clapperboard,
    castle: m.theme_icon_castle,
    baby: m.theme_icon_baby,
    sofa: m.theme_icon_sofa,
    "hat-glasses": m.theme_icon_hat_glasses,
  };
</script>

<script lang="ts">
  // All theme icons as one radio group. Until one is picked (`value` null) the fitting one is shown
  // as selected.
  import { tick } from "svelte";
  import { themeIconName, themeIconNames } from "../../lib/themeIcons";
  import ThemeIcon from "./ThemeIcon.svelte";

  let { value = $bindable(), auto }: { value: string | null; auto: string } = $props();

  const group = $props.id();
  const selected = $derived(value ?? themeIconName(auto));
  let grid = $state<HTMLDivElement>();

  async function reset() {
    value = null;
    // The button hides itself, so the focus moves to what is selected now.
    await tick();
    grid?.querySelector<HTMLInputElement>("input:checked")?.focus();
  }
</script>

<fieldset>
  <legend class="visually-hidden">{m.theme_icon()}</legend>
  <div class="grid" bind:this={grid}>
    {#each themeIconNames as name (name)}
      <label title={labels[name]()}>
        <input
          type="radio"
          class="visually-hidden"
          name={group}
          value={name}
          aria-label={labels[name]()}
          checked={selected === name}
          onchange={() => (value = name)}
        />
        <ThemeIcon {name} size={22} />
      </label>
    {/each}
  </div>
  <!-- Always there, so that nothing moves when it shows. -->
  <button type="button" class="reset" class:off={value === null} onclick={reset}>{m.theme_icon_reset()}</button>
</fieldset>

<style>
  fieldset {
    margin: 0;
    padding: 0;
    border: 0;
    min-width: 0;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(44px, 1fr));
    gap: 6px;
  }
  label {
    position: relative;
    height: 44px;
    border-radius: 14px;
    background: var(--fj-bg);
    color: var(--fj-text);
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
  }
  label:hover {
    background: var(--fj-tint);
  }
  label:has(input:checked) {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  label:has(input:focus-visible) {
    outline: 3px solid var(--fj-text);
    outline-offset: 2px;
  }
  .reset {
    min-height: 44px;
    margin-top: 4px;
    padding: 0;
    border: 0;
    background: transparent;
    font-size: 14px;
    font-weight: 600;
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .reset.off {
    visibility: hidden;
  }
</style>
