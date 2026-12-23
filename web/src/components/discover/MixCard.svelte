<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import type { Mix } from "../../lib/api";
  import { mixArtists, mixTitle } from "../../lib/mixes";
  import CollageCard from "./CollageCard.svelte";

  let { mix, onplay, busy = false }: { mix: Mix; onplay: () => void; busy?: boolean } = $props();
  const title = $derived(mixTitle(mix));
</script>

<CollageCard
  cover={mix}
  href={`/mixes/${mix.id}`}
  {title}
  sub={mix.kind === "discovery" ? m.mix_discovery_sub() : mixArtists(mix)}
  openLabel={m.mix_open({ name: title })}
  playLabel={m.mix_play({ name: title })}
  discovery={mix.kind === "discovery"}
  {busy}
  {onplay}
/>
