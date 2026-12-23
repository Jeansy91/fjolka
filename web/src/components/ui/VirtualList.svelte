<script lang="ts" generics="T">
  // Renders only the rows of a long list or grid that are near the screen,
  // so a library with thousands of albums keeps a small DOM. The page itself
  // scrolls (no inner scroll box). Columns come from the CSS grid of the
  // `class` given, so layouts and media queries stay in CSS; the row height
  // is measured from what is rendered.
  import type { Snippet } from "svelte";

  let {
    items,
    key,
    item,
    class: cls = "",
    frame = "",
    tag = "div",
    overscan = 800,
  }: {
    items: T[];
    key: (item: T, index: number) => unknown;
    item: Snippet<[T, number]>;
    class?: string;
    /** Class for the outer box, which spans the whole list (e.g. a card). */
    frame?: string;
    tag?: "div" | "ol";
    overscan?: number;
  } = $props();

  let outer = $state<HTMLDivElement>();
  let inner = $state<HTMLElement>();
  let columns = $state(1);
  let stride = $state(0); // row height plus row gap, px
  let gap = $state(0);
  let padding = $state(0);
  let viewTop = $state(0);
  let viewBottom = $state(typeof window === "undefined" ? 1000 : window.innerHeight);

  const rows = $derived(Math.ceil(items.length / columns));
  const first = $derived(stride ? Math.min(Math.max(0, Math.floor(viewTop / stride)), Math.max(rows - 1, 0)) : 0);
  const last = $derived(stride ? Math.min(rows, Math.max(first + 1, Math.ceil(viewBottom / stride))) : Math.min(rows, 12));
  const start = $derived(first * columns);
  const visible = $derived(items.slice(start, last * columns));

  function viewport() {
    if (!outer) return;
    const top = outer.getBoundingClientRect().top;
    viewTop = -top - overscan;
    viewBottom = -top + window.innerHeight + overscan;
  }

  function measure() {
    if (!inner) return;
    const cs = getComputedStyle(inner);
    const cols = cs.gridTemplateColumns.split(" ").filter((c) => c && c !== "none").length || 1;
    const g = parseFloat(cs.rowGap) || 0;
    const shown = Math.ceil(visible.length / cols);
    if (cols !== columns) columns = cols;
    if (g !== gap) gap = g;
    const pad = (parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0);
    if (pad !== padding) padding = pad;
    if (shown > 0) {
      const s = (inner.offsetHeight - padding + g) / shown;
      // Small differences come from rounding; ignoring them avoids jitter.
      if (Math.abs(s - stride) > 1) stride = s;
    }
    viewport();
  }

  $effect(() => {
    let frame = 0;
    const onScroll = () => {
      if (!frame) frame = requestAnimationFrame(() => ((frame = 0), viewport()));
    };
    addEventListener("scroll", onScroll, { passive: true });
    addEventListener("resize", onScroll, { passive: true });
    const ro = new ResizeObserver(() => measure());
    if (outer) ro.observe(outer);
    if (inner) ro.observe(inner);
    measure();
    return () => {
      removeEventListener("scroll", onScroll);
      removeEventListener("resize", onScroll);
      ro.disconnect();
      cancelAnimationFrame(frame);
    };
  });
</script>

<div bind:this={outer} class="virtual {frame}" style:height={stride ? `${Math.max(rows * stride - gap, 0) + padding}px` : undefined}>
  <svelte:element this={tag} bind:this={inner} class={cls} style:transform={first ? `translateY(${first * stride}px)` : undefined}>
    {#each visible as it, i (key(it, start + i))}
      {@render item(it, start + i)}
    {/each}
  </svelte:element>
</div>

<style>
  .virtual {
    position: relative;
  }
  /* Rendering is already limited here; placeholder sizes would break the measurement. */
  .virtual > :global(*) > :global(*) {
    content-visibility: visible;
  }
</style>
