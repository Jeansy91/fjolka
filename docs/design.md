# Design

The visual style of the Fjolka web app: principles, layout, typography, theme tokens and
core components. It is the source of truth for the frontend.

## Principles

- **Fresh but familiar.** Navigation and player sit where people expect them. The character
  comes from type, flat colour blocks and the discovery controls, not from effects.
- **Tidy and easy to navigate.** Five top-level sections, one primary action per block,
  generous spacing, no visual noise (no gradients, glows or glass).
- **Discovery is visible.** Every recommendation can say *why* it is there, and the
  discovery range control is a first-class element, not a hidden setting.
- **Light and dark.** The mode follows the system by default; every theme has both
  modes, and either one can be chosen instead.
- **Accessible.** Text contrast at least 4.5:1, touch targets at least 44 px, real buttons
  and links, visible focus.

## Logo

A play button shaped as a mountain, with the midnight sun rising behind it: music and
discovery. The icon sits on a rounded tile in the theme's `block` colour, so it follows the
active theme.
The wordmark is "fjolka" in lowercase, Familjen Grotesk Bold. Files, construction and rules
are in [`assets/logo`](../assets/logo/README.md).

## Layout

| Area | Description |
|------|-------------|
| Header | Full-width bar, 72 px, hairline bottom border. Wordmark left, tabs (Discover, Library, Radio, Playlists, Requests) with a 3 px underline on the active one, then theme, brightness menu (System, Light, Dark), search and profile on the right. No pill navigation. |
| Content | Rounded cards (18–24 px radius) on the page background. Discover: discovery range card, "Fresh find" colour block, "Tonight's crate" cover row; on screens wider than 1000 px a 320 px "Start a radio" column on the right. |
| Player | Full-width bar, 76 px, hairline top border, surface colour. Cover and title left, play/pause, times and a 4 px progress bar in the middle, radio status right. |

## Typography

- **Familjen Grotesk** (Google Fonts, OFL) for everything: 400, 500, 600, 700.
- Tabular numbers (`font-variant-numeric: tabular-nums`) for times, counts and stats.
- Scale: 36 page title · 28 feature title · 20 section title · 16 nav · 15 body · 13–14 meta.
- Headings use slight negative tracking (−0.02 to −0.03 em).

## Themes

Three themes, each with a light and a dark mode. Token names should become CSS custom properties (`--fj-bg`, `--fj-surface`, …).

| Token | Purpose |
|-------|---------|
| `bg` | Page background |
| `surface` | Cards, header, player |
| `text` | Primary text, primary dark buttons |
| `muted` | Secondary text |
| `line` | Hairlines and card outlines |
| `track` | Slider and progress track |
| `block` | Theme colour: colour blocks, badges, active marker |
| `onBlock` | Text and icons on `block` |
| `alt` | Second accent (covers, avatars) |
| `tint` / `altTint` | Soft backgrounds derived from `block` / `alt` |

### Nordlicht (default)

| Token | Light | Dark |
|-------|-------|------|
| bg | `#F5F6F4` | `#0E1116` |
| surface | `#FFFFFF` | `#161B22` |
| text | `#10151B` | `#EEF1F5` |
| muted | `#56606B` | `#9AA3B2` |
| line | `#E1E5E2` | `#262D38` |
| track | `#E7EAE8` | `#262D38` |
| block | `#3DDBB0` | `#3DDBB0` |
| onBlock | `#07251D` | `#07251D` |
| alt | `#B9B0FF` | `#8B7CF6` |
| tint | `#DDF7EE` | `#173A33` |
| altTint | `#ECE9FF` | `#2A2550` |

### Glut

| Token | Light | Dark |
|-------|-------|------|
| bg | `#F6F2EC` | `#141210` |
| surface | `#FFFFFF` | `#1E1B17` |
| text | `#1E1914` | `#F4ECE1` |
| muted | `#675C51` | `#B3A796` |
| line | `#E6DDD1` | `#332D27` |
| track | `#ECE4D9` | `#332D27` |
| block | `#FF7A45` | `#FF7A45` |
| onBlock | `#2A1006` | `#2A1006` |
| alt | `#F2D49B` | `#C9A86A` |
| tint | `#FFE3D6` | `#3A2418` |
| altTint | `#F8ECD5` | `#3A3020` |

### Fjord

| Token | Light | Dark |
|-------|-------|------|
| bg | `#F1F4F9` | `#0B1426` |
| surface | `#FFFFFF` | `#111D34` |
| text | `#0B1426` | `#E8F1FF` |
| muted | `#4F5F78` | `#93A6C4` |
| line | `#DCE3EE` | `#22345A` |
| track | `#E3E9F2` | `#22345A` |
| block | `#FFD23F` | `#FFD23F` |
| onBlock | `#231B00` | `#231B00` |
| alt | `#8CC8FF` | `#4E8FD6` |
| tint | `#FFF3C4` | `#3A3416` |
| altTint | `#DCEEFF` | `#16305A` |

`block` is a fill colour. Don't use it for small text on light backgrounds; use `text` there.

## Components

- **Discovery range.** Five stops: Favourites · Familiar · Close by · New to you · Uncharted.
  A 132 px map with 18 px radius on `track`: "you" (`onBlock` dot) at the left, rings in `surface`
  around it, songs as dots that get rarer further out. A `block` disc reaches the chosen stop; dots
  inside it are `onBlock`, outside `muted`. Below: the first and last stop, then the chosen stop's
  name and one line about it. Tap a zone or drag the edge.
- **Fresh find.** A `block`-coloured card with cover, title, a one-line "Why this?" and
  actions (Play, Artist radio, next).
- **Covers.** 1:1, 18 px radius. Until real artwork loads, a geometric placeholder in theme colours.
- **Theme icons.** Every theme playlist has one of the line icons in `web/src/lib/themeIcons.ts`
  (Lucide, 24 px grid): the fitting one, or for own themes the one the person chose. It sits at the
  top left of the cover collage as a flat `block` badge with an `onBlock` icon, no edge and no shadow
  (44 px, 14 px radius, 10 px in; on the theme's page 64 px, 20 px radius, 14 px in). The picker is
  a grid of 44 px tiles, the selected one `onBlock` on `block`.
- **Lossless tag.** Music in a lossless format carries a small flat tag reading "Lossless" in every
  language: 18 px high, 6 px radius, `tint` fill (`surface` on tinted rows), 11 px 600, never an
  edge. In song lists it has a column of its own before the length (phones: below the
  length). Lossy music gets none,
  and Settings, Appearance switches the tags off per device (no column is kept).
- **Buttons.** 44 px high, fully rounded. Primary: `onBlock` on `block` cards, `text` elsewhere.
  Secondary: 2 px outline.
- **Cards.** `surface` background, 1 px `line` outline, 24 px radius, no drop shadows.
- **Scrollbars.** Slim rounded thumb derived from `muted`, no track and no arrow buttons (mouse only; touch keeps the
  system overlay bars). Sideways rows also get previous/next buttons in the row head.
- **Sideways rows.** Where a row of cards goes on beyond an edge, it fades out there (`.fade-row`), as does the
  section strip of settings and administration. Rows that reach the screen edge on phones don't.
