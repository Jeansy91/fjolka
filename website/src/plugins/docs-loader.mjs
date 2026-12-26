import { readFileSync } from 'node:fs'
import { glob } from 'astro/loaders'
import { docsDir, pagePatterns } from '../site.mjs'

/** Plain text of a heading line: drops inline code ticks, emphasis and link syntax. */
function plain(s) {
  return s
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/[`*]/g, '')
    .trim()
}

/** First `# H1` outside fenced code. */
export function firstH1(text) {
  let fenced = false
  for (const line of text.split(/\r?\n/)) {
    if (/^\s*(```|~~~)/.test(line)) fenced = !fenced
    if (!fenced) {
      const m = /^#\s+(.+?)\s*#*\s*$/.exec(line)
      if (m) return plain(m[1])
    }
  }
  return undefined
}

/**
 * Loads docs/ as the Starlight `docs` collection. The files are plain GitHub Markdown without
 * frontmatter: the title comes from the first H1 (which the Markdown plugin removes from the body).
 */
export function fjolkaDocsLoader() {
  const inner = glob({ pattern: pagePatterns, base: docsDir })
  return {
    name: 'fjolka-docs',
    load: (ctx) =>
      inner.load({
        ...ctx,
        parseData: (entry) => {
          const title = firstH1(readFileSync(entry.filePath, 'utf8')) ?? entry.id
          return ctx.parseData({ ...entry, data: { title, ...entry.data } })
        },
      }),
  }
}
