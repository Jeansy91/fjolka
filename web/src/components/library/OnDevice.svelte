<script lang="ts">
  // The quiet mark of something that is downloaded. The caller places it; it
  // takes no room of its own when placed absolutely.
  import { m } from "../../lib/paraglide/messages.js";
  import Icon from "../ui/Icon.svelte";

  let { size = 16 }: { size?: number } = $props();
</script>

<span class="on-device" style:width="{size}px" style:height="{size}px" role="img" aria-label={m.off_on_device()} title={m.off_on_device()}>
  <Icon name="download" size={size - 5} />
</span>

<style>
  .on-device {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    border-radius: 50%;
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
</style>
