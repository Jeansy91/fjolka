// Shared by the config and the plugins: where the site lives and where the Markdown comes from.
import path from 'node:path'
import { fileURLToPath } from 'node:url'

// Both can be overridden for a custom domain, e.g. SITE_URL=https://fjolka.example BASE_PATH=/
export const site = process.env.SITE_URL || 'https://jeansy91.github.io'
const rawBase = process.env.BASE_PATH ?? '/fjolka'
export const base = rawBase === '/' || rawBase === '' ? '/' : '/' + rawBase.replace(/^\/+|\/+$/g, '')

export const repoUrl = 'https://github.com/Jeansy91/fjolka'

// DOCS_DIR points the build at another docs folder (to preview drafts). The default is ../docs.
// `npm run build` runs with website/ as the working directory.
export const docsDir = process.env.DOCS_DIR ? path.resolve(process.env.DOCS_DIR) : path.resolve('..', 'docs')

/** Only these files are pages; screenshots and other folders in docs/ are not. */
export const pagePatterns = ['*.md', 'admin/**/*.md', 'user/**/*.md', 'de/admin/**/*.md', 'de/user/**/*.md']

export const rootDir = fileURLToPath(new URL('..', import.meta.url))
