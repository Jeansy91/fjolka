// State of a sideways scrolling row, for the previous/next buttons in its head
// (see components/ui/RowArrows.svelte). Attach it with {@attach scroll.attach}.
// It also marks the element for the soft edges of `.fade-row` (app.css): a row
// with that class fades out wherever more of it lies beyond the edge.
export class RowScroll {
  atStart = $state(true);
  atEnd = $state(false);
  overflows = $state(false);
  #el: HTMLElement | null = null;

  attach = (el: HTMLElement) => {
    this.#el = el;
    let bar = -1;
    const update = () => {
      // Locals: reading the state here would make the attachment depend on it.
      const atStart = el.scrollLeft <= 1;
      const overflows = el.scrollWidth > el.clientWidth + 1;
      const atEnd = el.scrollLeft + el.clientWidth >= el.scrollWidth - 1;
      this.atStart = atStart;
      this.overflows = overflows;
      this.atEnd = atEnd;
      el.toggleAttribute("data-overflows", overflows);
      el.toggleAttribute("data-more-start", overflows && !atStart);
      el.toggleAttribute("data-more-end", overflows && !atEnd);
      // The height of the scrollbar, which the fade leaves alone.
      const height = el.offsetHeight - el.clientHeight;
      if (height !== bar) el.style.setProperty("--fj-fade-bar", `${(bar = height)}px`);
    };
    // Tabbing to a card must not leave it under a fade. After a frame, so the
    // browser's own scrolling to the focused element has happened.
    let frame = 0;
    const reveal = (e: FocusEvent) => {
      const target = e.target as HTMLElement;
      if (target === el || !target.matches(":focus-visible")) return;
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => revealCard(el, target));
    };
    // The row changing size, or tiles coming and going.
    const resize = new ResizeObserver(update);
    resize.observe(el);
    const children = new MutationObserver(update);
    // Class and style can change the width of the tiles (PicksCard.svelte).
    children.observe(el, { childList: true, attributes: true, attributeFilter: ["class", "style"] });
    el.addEventListener("scroll", update, { passive: true });
    el.addEventListener("focusin", reveal);
    update();
    return () => {
      resize.disconnect();
      children.disconnect();
      el.removeEventListener("scroll", update);
      el.removeEventListener("focusin", reveal);
      cancelAnimationFrame(frame);
      this.#el = null;
      this.overflows = false;
    };
  };

  page(dir: 1 | -1) {
    const el = this.#el;
    el?.scrollBy({ left: dir * el.clientWidth * 0.85, behavior: "smooth" });
  }
}

// Scrolls the row so that the card holding `target` is clear of both fades.
function revealCard(el: HTMLElement, target: HTMLElement) {
  const style = getComputedStyle(el);
  if (style.maskImage === "none") return;
  let card = target;
  while (card.parentElement && card.parentElement !== el) card = card.parentElement;
  const fade = parseFloat(style.getPropertyValue("--fj-fade-width")) || 0;
  const origin = el.getBoundingClientRect().left - el.scrollLeft;
  const rect = card.getBoundingClientRect();
  // The range of positions that show the whole card between the fades.
  const max = rect.left - origin - fade;
  const min = rect.right - origin + fade - el.clientWidth;
  if (el.scrollLeft > max) el.scrollTo({ left: max });
  else if (el.scrollLeft < min) {
    // The next snap position that far, or snapping would pull the row back.
    const snap = Array.from(el.children, (c) => c.getBoundingClientRect().left - origin - fade).find((x) => x >= min);
    el.scrollTo({ left: Math.min(snap ?? min, max) });
  }
}
