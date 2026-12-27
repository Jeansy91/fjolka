<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import type { Theme } from "../../lib/api";
  import CollageCard from "./CollageCard.svelte";
  import ThemeIcon from "./ThemeIcon.svelte";

  let { theme, onplay, busy = false }: { theme: Theme; onplay: () => void; busy?: boolean } = $props();
  const sub = $derived(theme.terms.length ? theme.terms.slice(0, 2).join(" · ") : m.track_count({ count: String(theme.trackCount) }));
</script>

<CollageCard
  cover={theme}
  href={`/themes/${theme.id}`}
  title={theme.name}
  {sub}
  openLabel={m.theme_open({ name: theme.name })}
  playLabel={m.theme_play({ name: theme.name })}
  breakTitle
  {busy}
  {onplay}
>
  {#snippet badge()}
    <ThemeIcon name={theme.icon} size={24} />
  {/snippet}
</CollageCard>
