// Inserting a placeholder into a file name template.

export type Range = { start: number; end: number };

// Puts token in place of the range; without one, before a trailing ".{ext}".
// The returned caret sits right after the token.
export function insertText(text: string, token: string, range?: Range): { text: string; caret: number } {
  const end = text.endsWith(".{ext}") ? text.length - ".{ext}".length : text.length;
  const at = range ?? { start: end, end };
  return { text: text.slice(0, at.start) + token + text.slice(at.end), caret: at.start + token.length };
}
