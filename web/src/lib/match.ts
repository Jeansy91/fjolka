// Title matching like the server's search, for the "Show all" links of the
// search overview: the chips they lead to only match titles.

// The same table as the replacer of internal/textnorm.
const replacements: Record<string, string> = { ß: "ss", æ: "ae", ø: "o", œ: "oe", ł: "l", đ: "d", þ: "th" };

/** Lowercases, strips diacritics and collapses whitespace, like textnorm.Fold. */
export function fold(s: string): string {
  return s
    .toLowerCase()
    .replace(/[ßæøœłđþ]/g, (c) => replacements[c])
    .normalize("NFD")
    .replace(/\p{Mn}/gu, "")
    .split(/\p{White_Space}+/u)
    .filter(Boolean)
    .join(" ");
}

/** True when the title contains every word of the query (at most 8, as on the server). */
export function matchesTitle(q: string, title: string): boolean {
  const folded = fold(title);
  return fold(q)
    .split(" ")
    .slice(0, 8)
    .every((word) => folded.includes(word));
}
