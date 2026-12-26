// Screenshots and the quick start come straight from the repository, so they never drift.
import readme from '../../../README.md?raw'
import type { Lang } from './copy'

const files = import.meta.glob<ImageMetadata>('../../../docs/screenshots/*.png', { eager: true, import: 'default' })

/** docs/screenshots/<name>.png; German pages take <name>-de.png when there is one. */
export function shot(name: string, lang: Lang): ImageMetadata {
  const find = (n: string) => files[`../../../docs/screenshots/${n}.png`]
  const img = (lang === 'de' && find(`${name}-de`)) || find(name)
  if (!img) throw new Error(`missing screenshot docs/screenshots/${name}.png`)
  return img
}

function quickStart(fence: string): string {
  const section = readme.split(/^## Quick start$/m)[1]?.split(/^## /m)[0] ?? ''
  const match = new RegExp('^```' + fence + '\\n([\\s\\S]*?)^```', 'm').exec(section)
  if (!match) throw new Error(`no ${fence} block under "## Quick start" in README.md`)
  return match[1].trimEnd()
}

export const composeSnippet = quickStart('yaml')
export const envSnippet = quickStart('sh')
