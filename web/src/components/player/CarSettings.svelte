<script lang="ts">
  // Settings of the Android app for Android Auto, and how to set the car up
  // outside Fjolka. Only shown inside the app (docs/android.md).
  import { m } from "../../lib/paraglide/messages.js";
  import { player } from "../../lib/player.svelte";
  import GuideWizard, { type Step } from "../ui/GuideWizard.svelte";
  import Icon from "../ui/Icon.svelte";
  import Switch from "../ui/Switch.svelte";

  let guide = $state(false);
  const steps = $derived<Step[]>([
    { title: m.car_g1_title(), text: m.car_g1_text(), items: [m.car_g1_a(), m.car_g1_b(), m.car_g1_c()] },
    { title: m.car_g2_title(), text: m.car_g2_text(), hint: m.car_g2_hint() },
    { title: m.car_g3_title(), text: m.car_g3_text() },
  ]);
</script>

<section class="card">
  <h2><Icon name="phone" size={20} /> {m.car_title()}</h2>
  <!-- An older app doesn't tell the value: no switch that does nothing. -->
  {#if player.carAutoplay !== null}
    <div class="toggle">
      <div class="text">
        <strong id="car-autoplay">{m.car_autoplay()}</strong>
        <small class="muted">{m.car_autoplay_hint()}</small>
      </div>
      <Switch checked={player.carAutoplay} labelledby="car-autoplay" onchange={(on) => player.setCarAutoplay(on)} />
    </div>
  {/if}
  <div class="row">
    <button type="button" class="btn btn-secondary" onclick={() => (guide = true)}>{m.car_guide_open()}</button>
  </div>
</section>

{#if guide}
  <GuideWizard title={m.car_guide_title()} {steps} onclose={() => (guide = false)} />
{/if}

<style>
  .toggle {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
</style>
