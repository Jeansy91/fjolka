#!/usr/bin/env node
// Checks the built site: internal links, assets and anchors resolve, nothing is loaded from another
// host, no inline script is left, and every guide page has its German twin.
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import path from 'node:path'
import { base, docsDir, site } from '../src/site.mjs'

const dist = path.resolve('dist')
const root = base.replace(/\/$/, '')
const errors = []

const walk = (d) =>
  readdirSync(d, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? walk(path.join(d, e.name)) : [path.join(d, e.name)]))

for (const section of ['admin', 'user']) {
  for (const f of readdirSync(path.join(docsDir, section))) {
    if (f.endsWith('.md') && !existsSync(path.join(docsDir, 'de', section, f))) errors.push(`docs/de/${section}/${f} is missing`)
  }
}

const decode = (s) => s.replace(/&(amp|#38|#x26);/g, '&').replace(/&quot;|&#34;|&#x22;/g, '"').replace(/&#39;|&#x27;/g, "'")
function withoutComments(html) {
  let out = html
  let before
  do {
    before = out
    out = out.replace(/<!--[\s\S]*?-->/g, '')
  } while (out !== before)
  return out
}
// The Cast SDKs may only be loaded from Google, so the custom receiver and its test page are the two
// exceptions to "nothing from another host".
const castPages = new Set(['cast/receiver.html', 'cast/test.html'])
const castOrigin = 'https://www.gstatic.com'

const pages = new Map() // file -> { html, ids }
for (const file of walk(dist).filter((f) => f.endsWith('.html'))) {
  const html = withoutComments(readFileSync(file, 'utf8'))
  const ids = new Set([...html.matchAll(/\s(?:id|name)="([^"]*)"/g)].map((m) => decode(m[1])))
  pages.set(file, { html, ids })
}

for (const [file, { html }] of pages) {
  const name = path.relative(dist, file)
  const url = new URL(`${root}/${name.split(path.sep).join('/').replace(/index\.html$/, '')}`, site)
  if (/<script(?![^>]*\ssrc=)(?![^>]*type="application\/(ld\+)?json")[^>]*>/i.test(html)) errors.push(`${name}: inline <script>`)
  for (const [, tag, attrs] of html.matchAll(/<([a-z][a-z0-9-]*)((?:\s+[^\s"'>\/=]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s"'=<>`]+))?)*)\s*\/?>/gi)) {
    const loads = tag !== 'a' && !(tag === 'link' && !/rel="(stylesheet|icon|preload|modulepreload|preconnect|dns-prefetch)/.test(attrs))
    // The 404 page names addresses for itself that do not exist as files.
    if (name === '404.html' && tag === 'link' && /rel="(canonical|alternate)"/.test(attrs)) continue
    for (const [, attr, value] of attrs.matchAll(/\s(href|src|srcset)="([^"]*)"/g)) {
      const refs = attr === 'srcset' ? value.split(',').map((v) => v.trim().split(/\s+/)[0]) : [value]
      for (const raw of refs) {
        const ref = decode(raw)
        if (!ref || ref.startsWith('data:') || /^(mailto|tel):/.test(ref)) continue
        const target = new URL(ref, url)
        if (target.origin !== url.origin) {
          const castSdk = target.origin === castOrigin && castPages.has(name.split(path.sep).join('/'))
          if (loads && !castSdk) errors.push(`${name}: <${tag}> loads from another host: ${ref}`)
          continue
        }
        // Absolute links to other sites on the same host are not ours to check.
        if (/^[a-z]+:/i.test(ref) && !target.pathname.startsWith(`${root}/`)) continue
        if (!target.pathname.startsWith(`${root}/`)) {
          errors.push(`${name}: link outside the base path: ${ref}`)
          continue
        }
        let dest = path.join(dist, decodeURIComponent(target.pathname.slice(root.length)))
        if (existsSync(dest) && statSync(dest).isDirectory()) dest = path.join(dest, 'index.html')
        if (!existsSync(dest)) errors.push(`${name}: dead link or missing file: ${ref}`)
        else if (target.hash.length > 1 && pages.has(dest) && !pages.get(dest).ids.has(decodeURIComponent(target.hash.slice(1))))
          errors.push(`${name}: missing anchor: ${ref}`)
      }
    }
  }
}

for (const file of walk(dist).filter((f) => f.endsWith('.css'))) {
  if (/url\(\s*["']?(https?:)?\/\//i.test(readFileSync(file, 'utf8'))) errors.push(`${path.relative(dist, file)}: loads from another host`)
}

if (errors.length) {
  console.error(`check-dist: ${errors.length} problem(s):`)
  for (const e of [...new Set(errors)]) console.error('  - ' + e)
  process.exit(1)
}
console.log(`check-dist: ${pages.size} pages ok`)
