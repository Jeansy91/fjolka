# Fjolka logo

The mark is a fir tree made of equalizer bars. The light segment above the tallest bar is the
peak indicator: the one new find that rises above what you already know.

| File | Use |
|------|-----|
| `fjolka-icon.svg` | App icon and favicon, Nordlicht (default). |
| `fjolka-icon-glut.svg`, `fjolka-icon-fjord.svg` | App icon in the other two themes. |
| `fjolka-logo.svg` | Icon and wordmark, for light backgrounds. |
| `fjolka-logo-dark.svg` | Icon and wordmark, for dark backgrounds. |
| `fjolka-mark.svg` | The bars alone in one colour (`currentColor`), e.g. for monochrome or print. |
| `fjolka-wordmark.svg` | The wordmark alone in one colour (`currentColor`). |
| `png/icon-192.png`, `png/icon-512.png` | Raster app icons. |
| `png/icon-maskable-512.png` | Full-bleed icon with safe zone, for PWA `maskable` icons. |

The web app uses `web/public/favicon.svg`, `web/public/apple-touch-icon.png` and an inline
copy of the icon in `Header.svelte` that follows the active theme.

## Construction

- 64 × 64 grid, tile corner radius 15.
- Five bars, 7 wide with round ends, bottoms on y = 52, heights 12 · 22 · 26 · 22 · 12.
- Peak segment 7 × 9 at y = 10, always white.
- Tile in the theme's `block` colour, bars in `onBlock`.
- Wordmark: "fjolka" in lowercase, Familjen Grotesk Bold, tracking −0.03 em, converted to
  outlines. In a lockup the icon is as tall as the wordmark's font size plus about 15 %,
  with a gap of a quarter of the icon's height.

## Rules

- Don't add gradients, shadows or outlines, and don't change the bar proportions.
- On a coloured or busy background, use the icon with its tile, not the bare mark.
- Keep clear space around the logo of at least half the icon's height.
- The smallest size for the icon is 16 px; below 24 px, use the icon without the wordmark.
