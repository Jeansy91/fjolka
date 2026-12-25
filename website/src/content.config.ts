import { defineCollection } from 'astro:content'
import { z } from 'astro/zod'
import { docsSchema, i18nSchema } from '@astrojs/starlight/schema'
import { i18nLoader } from '@astrojs/starlight/loaders'
import { fjolkaDocsLoader } from './plugins/docs-loader.mjs'

export const collections = {
  // Single source of truth: the Markdown in the repository's docs/ folder.
  docs: defineCollection({ loader: fjolkaDocsLoader(), schema: docsSchema() }),
  i18n: defineCollection({
    loader: i18nLoader(),
    schema: i18nSchema({
      extend: z.object(
        Object.fromEntries(
          [
            'appearance',
            'colour',
            'brightness',
            'sponsor',
            'footer.tagline',
            'footer.nav',
            'footer.guides',
            'footer.admin',
            'footer.user',
            'footer.reference',
            'footer.project',
            'footer.github',
            'footer.releases',
            'footer.changelog',
            'footer.wiki',
            'footer.community',
            'footer.issues',
            'footer.contributing',
            'footer.security',
            'footer.sponsor',
            'footer.license',
            'footer.demo',
          ].map((key) => [`site.${key}`, z.string().optional()]),
        ),
      ),
    }),
  }),
}
