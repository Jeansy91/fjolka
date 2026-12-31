<script lang="ts">
  // In the Android app: the Bluetooth audio devices the phone is connected to,
  // and Android's own output switcher to change where the sound goes.
  import { m } from "../../lib/paraglide/messages.js";
  import { player } from "../../lib/player.svelte";
  import Icon from "../ui/Icon.svelte";

  const devices = $derived(player.bluetooth ?? []);
</script>

<section aria-label="Bluetooth">
  <h3>Bluetooth</h3>

  <ul>
    {#each devices as d, i (i)}
      <!-- While a Chromecast plays, the phone's sound is not the music. -->
      {@const active = d.active && !player.remote}
      <li class:active>
        <button type="button" class="device" aria-current={active ? "true" : undefined} onclick={() => player.chooseOutput()}>
          <Icon name="headphones" size={22} />
          <span class="text">
            <span class="name">{d.name || m.bt_unknown()}</span>
            <span class="muted model">{active ? m.bt_active() : m.bt_connected()}</span>
          </span>
        </button>
      </li>
    {/each}
    <li>
      <button type="button" class="device" onclick={() => player.chooseOutput()}>
        <Icon name="bluetooth" size={22} />
        <span class="text">
          <span class="name">{m.bt_choose()}</span>
          <span class="muted model">{m.bt_choose_hint()}</span>
        </span>
      </button>
    </li>
  </ul>
</section>

<style>
  section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  h3 {
    margin: 0;
    padding-left: 4px;
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
    letter-spacing: 0;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  /* Flat fills only, no outlines. */
  li {
    display: flex;
    border-radius: 16px;
  }
  li.active {
    background: var(--fj-tint);
  }
  li:not(.active) .device:hover {
    background: var(--fj-bg);
  }
  .device {
    flex: 1;
    min-width: 0;
    min-height: 56px;
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 8px 12px;
    border: 0;
    border-radius: 16px;
    background: transparent;
    text-align: left;
  }
  .device :global(svg) {
    flex-shrink: 0;
  }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .name {
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .model {
    font-size: 13px;
  }
</style>
