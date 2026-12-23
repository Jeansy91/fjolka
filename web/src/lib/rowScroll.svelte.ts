// State of a sideways scrolling row, for the previous/next buttons in its head
// (see components/RowArrows.svelte). Attach it with {@attach scroll.attach}.
export class RowScroll {
  atStart = $state(true);
  atEnd = $state(false);
  overflows = $state(false);
  #el: HTMLElement | null = null;

  attach = (el: HTMLElement) => {
    this.#el = el;
    const update = () => {
      this.atStart = el.scrollLeft <= 1;
      this.overflows = el.scrollWidth > el.clientWidth + 1;
      this.atEnd = el.scrollLeft + el.clientWidth >= el.scrollWidth - 1;
    };
    // The row changing size, or tiles coming and going.
    const resize = new ResizeObserver(update);
    resize.observe(el);
    const children = new MutationObserver(update);
    children.observe(el, { childList: true });
    el.addEventListener("scroll", update, { passive: true });
    update();
    return () => {
      resize.disconnect();
      children.disconnect();
      el.removeEventListener("scroll", update);
      this.#el = null;
      this.overflows = false;
    };
  };

  page(dir: 1 | -1) {
    const el = this.#el;
    el?.scrollBy({ left: dir * el.clientWidth * 0.85, behavior: "smooth" });
  }
}
