<script lang="ts">
  // Invisible sentinel that calls `onvisible` when it scrolls into view,
  // used for infinite scrolling with cursor pagination.
  // An IntersectionObserver only reports changes, so it is created anew after
  // each load: a sentinel still in view (a short page) then reports again.
  // Don't keep it mounted after a failed load, that would retry without end.
  let { onvisible, loading }: { onvisible: () => void; loading: boolean } = $props();
  let el: HTMLDivElement;

  $effect(() => {
    if (loading) return;
    const io = new IntersectionObserver((entries) => entries.some((e) => e.isIntersecting) && onvisible(), {
      rootMargin: "800px 0px",
    });
    io.observe(el);
    return () => io.disconnect();
  });
</script>

<div bind:this={el} aria-hidden="true" style="height:1px"></div>
