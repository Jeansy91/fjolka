// The colour the Android app puts behind its system bars: the page's background.

// The app's launcher icon follows the colour theme, so its name goes along.
const names = ["nordlicht", "glut", "fjord"];

/** Null while the page has none to show. */
export function pageTheme(): { background: string; dark: boolean; name?: string } | null {
  const root = typeof document === "undefined" ? undefined : document.documentElement;
  if (!root || typeof getComputedStyle !== "function") return null;
  // Computed colours are "rgb(r, g, b)", with an alpha of 0 where none is set.
  const [r, g, b, alpha] = (getComputedStyle(root).backgroundColor.match(/[\d.]+/g) ?? []).map(Number);
  if (b === undefined || alpha === 0) return null;
  const hex = [r, g, b].map((c) => Math.round(c).toString(16).padStart(2, "0")).join("");
  const name = root.dataset.theme;
  return { background: `#${hex}`, dark: root.dataset.mode === "dark", ...(name && names.includes(name) ? { name } : {}) };
}

/** Calls `changed` whenever theme or mode change, the system's included. */
export function watchTheme(changed: () => void) {
  if (typeof MutationObserver === "function" && document.documentElement) {
    new MutationObserver(changed).observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme", "data-mode"] });
  }
  if (typeof matchMedia === "function") matchMedia("(prefers-color-scheme: dark)").addEventListener("change", changed);
}
