<script lang="ts">
  // Volume icon and slider, for the player bar and the devices panel.
  import Icon from "../ui/Icon.svelte";

  interface Props {
    /** 0 to 1; null while it is not known. */
    value: number | null;
    label: string;
    onchange: (value: number) => void;
    disabled?: boolean;
    /** For touch: a high hit area, and the thumb doesn't wait for a hover. */
    thumb?: boolean;
  }
  let { value, label, onchange, disabled = false, thumb = false }: Props = $props();
</script>

<label class="vol" class:thumb>
  <Icon name={value === 0 ? "mute" : "volume"} />
  <input
    class="fj-range"
    type="range"
    min="0"
    max="1"
    step="0.01"
    value={value ?? 0}
    style:--p={`${(value ?? 0) * 100}%`}
    aria-label={label}
    {disabled}
    oninput={(e) => onchange(Number(e.currentTarget.value))}
  />
</label>

<style>
  .vol {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--fj-text);
  }
  .vol :global(svg) {
    flex-shrink: 0;
  }
  input:disabled {
    opacity: 0.4;
  }
  .thumb input {
    height: 44px;
  }
  .thumb input::-webkit-slider-thumb {
    opacity: 1;
  }
  .thumb input::-moz-range-thumb {
    opacity: 1;
  }
</style>
