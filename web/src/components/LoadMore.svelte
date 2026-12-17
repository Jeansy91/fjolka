<script lang="ts">
  // Invisible sentinel that calls `onvisible` when it scrolls into view,
  // used for infinite scrolling with cursor pagination.
  let { onvisible }: { onvisible: () => void } = $props();
  let el: HTMLDivElement;

  $effect(() => {
    const io = new IntersectionObserver((entries) => entries.some((e) => e.isIntersecting) && onvisible(), {
      rootMargin: "800px 0px",
    });
    io.observe(el);
    return () => io.disconnect();
  });
</script>

<div bind:this={el} aria-hidden="true" style="height:1px"></div>
