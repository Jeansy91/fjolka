# Fjolka logo

The mark is a play button shaped as a mountain, with the midnight sun rising behind it: music
and discovery.

| File | Use |
|------|-----|
| `fjolka-icon.svg` | App icon and favicon, Nordlicht (default). |
| `fjolka-icon-glut.svg`, `fjolka-icon-fjord.svg` | App icon in the other two themes. |
| `fjolka-logo.svg` | Icon and wordmark, for light backgrounds. |
| `fjolka-logo-dark.svg` | Icon and wordmark, for dark backgrounds. |
| `fjolka-mark.svg` | The mark alone in one colour (`currentColor`), e.g. for monochrome or print. |
| `fjolka-wordmark.svg` | The wordmark alone in one colour (`currentColor`). |
| `png/icon-192.png`, `png/icon-512.png` | Raster app icons. |
| `png/icon-maskable-512.png` | Full-bleed icon with safe zone, for PWA `maskable` icons. |
| `png/social-preview.png` | 1280 × 640 link preview for the GitHub repository (Settings, General, Social preview). |

The web app uses `web/public/favicon.svg` and `web/public/apple-touch-icon.png`, their `-glut`
and `-fjord` variants, and an inline copy of the icon in `LogoMark.svelte`; all of them follow
the active theme, as does the Android app's launcher icon.

## Construction

- 64 × 64 grid, tile corner radius 15.
- Play: `M15 19 C15 15 18.5 13.5 21.8 15.4 L50 31.5 Q56.1 35 50 38.5 L21.8 54.6 C18.5 56.5 15 55 15 51 Z`
- Sun: `M29.52 17.27 A11.5 11.5 0 1 1 49.40 28.62 Z`, always white in the coloured versions.
- Single-colour sun (`SUN_MONO`): `M30.57 15.80 A11.5 11.5 0 1 1 50.39 27.12 Z`. Every single-colour version
  uses it with the play shape; the wider gap keeps the two shapes apart at small sizes.
- Tile in the theme's `block` colour, play shape in `onBlock`.
- Wordmark: "fjolka" in lowercase, Familjen Grotesk Bold, tracking −0.03 em, converted to
  outlines. In a lockup the icon is as tall as the wordmark's font size plus about 15 %,
  with a gap of a quarter of the icon's height.

## Rules

- Don't add gradients, shadows or outlines, and don't change the shapes or their proportions.
- On a coloured or busy background, use the icon with its tile, not the bare mark.
- Keep clear space around the logo of at least half the icon's height.
- The smallest size for the icon is 16 px; below 24 px, use the icon without the wordmark.
