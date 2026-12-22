<script lang="ts">
  // Where the music plays. Each kind of output is a section of its own.
  import { m } from "../lib/paraglide/messages.js";
  import CastDevices from "./CastDevices.svelte";
  import Modal from "./Modal.svelte";

  let { onclose }: { onclose: () => void } = $props();
</script>

<Modal title={m.scast_title()} width={460} {onclose}>
  <CastDevices onpicked={onclose} />
</Modal>
