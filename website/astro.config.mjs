import path from 'node:path'
import { cpSync, existsSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'astro/config'
import starlight from '@astrojs/starlight'
import { satteri } from '@astrojs/markdown-satteri'
import { externalizeScripts } from './src/plugins/externalize-scripts.mjs'
import { docsLinks } from './src/plugins/docs-links.mjs'
import { base, docsDir, repoUrl, site } from './src/site.mjs'

// Serves docs/screenshots at <base>/screenshots/ (dev) and copies them into dist (build).
const screenshotsDir = path.join(docsDir, 'screenshots')
const screenshots = {
  name: 'fjolka-screenshots',
  hooks: {
    'astro:server:setup': ({ server }) => {
      const prefix = (base === '/' ? '' : base) + '/screenshots/'
      server.middlewares.use((req, res, next) => {
        const url = (req.url || '').split('?')[0]
        if (!url.startsWith(prefix)) return next()
        const f = path.join(screenshotsDir, path.basename(decodeURI(url)))
        if (!existsSync(f)) return next()
        res.setHeader('Content-Type', 'image/png')
        res.end(readFileSync(f))
      })
    },
    'astro:build:done': ({ dir }) => {
      cpSync(screenshotsDir, path.join(fileURLToPath(dir), 'screenshots'), { recursive: true })
    },
  },
}

// The sidebar order is also the order of the GitHub wiki (scripts/wiki-sync reads these lists).
const admin = [
  'installation',
  'reverse-proxy',
  'configuration',
  'first-steps',
  'users',
  'library',
  'metadata',
  'cover-check',
  'cleanup',
  'downloads',
  'requests',
  'leftovers',
  'playback',
  'backup-and-updates',
  'troubleshooting',
]
const user = ['getting-started', 'discover', 'library', 'playback', 'playlists', 'requests', 'devices', 'apps', 'account']
const reference = [
  'acquisition',
  'artist-files',
  'casting',
  'covercheck',
  'library-cleanup',
  'playlist-import',
  'retouch',
  'subsonic',
  'android',
  'architecture',
  'design',
  'development',
  'roadmap',
]

const guide = (dir, slugs) => [
  { slug: dir, label: 'Overview', translations: { de: 'Übersicht' } },
  ...slugs.map((s) => ({ slug: `${dir}/${s}` })),
]

export default defineConfig({
  site,
  base,
  trailingSlash: 'always',
  build: { inlineStylesheets: 'never' },
  vite: {
    build: { assetsInlineLimit: 0 },
    // The landing page reads the range geometry, screenshots and README from the repository.
    server: { fs: { allow: ['..'] } },
  },
  markdown: { processor: satteri({ mdastPlugins: [docsLinks()] }) },
  integrations: [
    screenshots,
    externalizeScripts(),
    starlight({
      title: 'fjolka',
      description: 'A self-hosted music server for your own library, focused on discovery.',
      favicon: '/favicon.svg',
      social: [{ icon: 'github', label: 'GitHub', href: repoUrl }],
      pagination: false,
      defaultLocale: 'root',
      locales: {
        root: { label: 'English', lang: 'en' },
        de: { label: 'Deutsch', lang: 'de' },
      },
      customCss: [
        '@fontsource/familjen-grotesk/400.css',
        '@fontsource/familjen-grotesk/500.css',
        '@fontsource/familjen-grotesk/600.css',
        '@fontsource/familjen-grotesk/700.css',
        './src/styles/tokens.css',
        './src/styles/starlight.css',
        './src/styles/landing.css',
      ],
      expressiveCode: {
        styleOverrides: {
          borderRadius: '12px',
          borderColor: 'var(--fj-line)',
          frames: { shadowColor: 'transparent' },
        },
      },
      components: {
        FallbackContentNotice: './src/components/FallbackContentNotice.astro',
        Footer: './src/components/Footer.astro',
        Header: './src/components/Header.astro',
        LanguageSelect: './src/components/LanguageSelect.astro',
        MobileMenuFooter: './src/components/MobileMenuFooter.astro',
        PageTitle: './src/components/PageTitle.astro',
        SiteTitle: './src/components/SiteTitle.astro',
        SocialIcons: './src/components/SocialIcons.astro',
        ThemeProvider: './src/components/ThemeProvider.astro',
        ThemeSelect: './src/components/ThemeSelect.astro',
      },
      head: [
        { tag: 'meta', attrs: { property: 'og:image', content: new URL(base.replace(/\/$/, '') + '/og.png', site).href } },
        { tag: 'meta', attrs: { name: 'twitter:card', content: 'summary_large_image' } },
      ],
      sidebar: [
        { label: 'Admin guide', translations: { de: 'Admin-Handbuch' }, items: guide('admin', admin) },
        { label: 'User guide', translations: { de: 'Benutzerhandbuch' }, items: guide('user', user) },
        { label: 'Reference', translations: { de: 'Referenz' }, items: reference.map((slug) => ({ slug })) },
      ],
    }),
  ],
})
