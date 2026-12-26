import { createHash } from 'node:crypto'
import { readdir, readFile, writeFile, mkdir } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { base } from '../site.mjs'

/**
 * Moves every remaining inline classic <script> (Starlight ships a few: sidebar state, search
 * shortcut hint) into an external file under _astro/, so the site works with a CSP that forbids
 * 'unsafe-inline' for scripts. Data blocks (type="application/json" and similar) are left alone.
 */
export function externalizeScripts() {
  return {
    name: 'fjolka-externalize-scripts',
    hooks: {
      'astro:build:done': async ({ dir }) => {
        const root = fileURLToPath(dir)
        const prefix = base === '/' ? '' : base
        await mkdir(path.join(root, '_astro'), { recursive: true })
        const re = /<script\b([^>]*)>([\s\S]*?)<\/script\b[^>]*>/gi
        const walk = async (d) => {
          for (const e of await readdir(d, { withFileTypes: true })) {
            const p = path.join(d, e.name)
            if (e.isDirectory()) await walk(p)
            else if (e.name.endsWith('.html')) await handle(p)
          }
        }
        const handle = async (file) => {
          const html = await readFile(file, 'utf8')
          const jobs = []
          const out = html.replace(re, (m, attrs, body) => {
            if (/\ssrc\s*=/.test(attrs) || !body.trim()) return m
            const type = /\stype\s*=\s*["']?([^"'\s>]+)/.exec(attrs)?.[1]
            if (type && type !== 'text/javascript' && type !== 'module') return m
            const name = `inline.${createHash('sha256').update(body).digest('hex').slice(0, 10)}.js`
            jobs.push(writeFile(path.join(root, '_astro', name), body))
            const kind = type === 'module' ? ' type="module"' : ''
            return `<script${kind} src="${prefix}/_astro/${name}"${/aria-hidden/.test(attrs) ? ' aria-hidden="true"' : ''}></script>`
          })
          if (jobs.length) {
            await Promise.all(jobs)
            await writeFile(file, out)
          }
        }
        await walk(root)
      },
    },
  }
}
