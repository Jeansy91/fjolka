<script lang="ts">
  // How to install the Android app, from the settings and from the hint.
  import { m } from "../../lib/paraglide/messages.js";
  import GuideWizard, { type Step } from "../ui/GuideWizard.svelte";

  /** `started`: the download runs already. */
  let { onclose, started = false }: { onclose: () => void; started?: boolean } = $props();

  const steps = $derived<Step[]>([
    started ? { title: m.andapp_g1_started_title(), text: m.andapp_g1_started_text() } : { title: m.andapp_g1_title(), text: m.andapp_g1_text() },
    { title: m.andapp_g2_title(), text: m.andapp_g2_text() },
    { title: m.andapp_g3_title(), items: [m.andapp_g3_a({ address: location.origin }), m.andapp_g3_b(), m.andapp_g3_c()] },
  ]);
</script>

<GuideWizard title={m.andapp_guide_title()} {steps} {onclose} />
