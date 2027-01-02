<script lang="ts">
  // A QR code as inline SVG: always dark modules on white with its quiet zone, in every theme.
  // The encoder is only loaded when a code is shown.
  let { text, label }: { text: string; label: string } = $props();

  let qr = $state<{ size: number; path: string } | null>(null);
  $effect(() => {
    const value = text;
    let stale = false;
    import("uqr").then(({ encode }) => {
      if (stale) return;
      const { size, data } = encode(value, { ecc: "M", border: 4 });
      let path = "";
      data.forEach((row, y) => row.forEach((dark, x) => dark && (path += `M${x} ${y}h1v1h-1z`)));
      qr = { size, path };
    });
    return () => (stale = true);
  });
</script>

<div class="qr">
  {#if qr}
    <svg viewBox="0 0 {qr.size} {qr.size}" role="img" aria-label={label} shape-rendering="crispEdges">
      <rect width={qr.size} height={qr.size} fill="#fff" />
      <path d={qr.path} fill="#000" />
    </svg>
  {/if}
</div>

<style>
  .qr {
    align-self: center;
    flex-shrink: 0;
    width: min(220px, 100%);
    aspect-ratio: 1;
    background: #fff;
    border-radius: 12px;
    overflow: hidden;
  }
  svg {
    display: block;
    width: 100%;
    height: 100%;
  }
</style>
