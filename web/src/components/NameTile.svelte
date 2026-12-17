<script lang="ts">
  // A round tile with the first letter of a name, for artists that are not
  // in the library and so have no photo. The colours vary with the name.
  let { name, size = "48px" }: { name: string; size?: string } = $props();

  const variants = [
    { bg: "var(--fj-alt-tint)", fg: "var(--fj-text)" },
    { bg: "var(--fj-tint)", fg: "var(--fj-text)" },
    { bg: "var(--fj-alt)", fg: "var(--fj-text)" },
    { bg: "var(--fj-text)", fg: "var(--fj-bg)" },
  ];
  const v = $derived(variants[[...name].reduce((n, c) => n + c.charCodeAt(0), 0) % variants.length]);
  const letter = $derived([...name.trim()][0]?.toUpperCase() ?? "?");
</script>

<span class="tile" style:width={size} style:background={v.bg} style:color={v.fg} aria-hidden="true">{letter}</span>

<style>
  .tile {
    aspect-ratio: 1 / 1;
    border-radius: 50%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-weight: 700;
    font-size: 1.1em;
    flex-shrink: 0;
  }
</style>
