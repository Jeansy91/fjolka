// Made-up songs for the landing page, one list per stop of the discovery range. Artists and title
// words come from scripts/demo/generate.py; the reasons are the app's own wording (web/messages).
import type { Lang } from './copy'

export interface Song {
  title: string
  artist: string
  /** Placeholder variant, as in web/src/components/library/Cover.svelte. */
  cover: 0 | 1 | 2 | 3 | 4
  reason: Record<Lang, string>
}

const song = (title: string, artist: string, cover: Song['cover'], en: string, de: string): Song => ({
  title,
  artist,
  cover,
  reason: { en, de },
})

export const stops: Song[][] = [
  [
    song('Northern Lantern', 'Marlow Quist', 0, 'You play this often', 'Hörst du oft'),
    song('Glass Harbour', 'Ondine Vale', 1, 'You liked this song', 'Du hast den Song geliked'),
    song('Slow Tide', 'The Lowtide Orchestra', 2, 'You play this often', 'Hörst du oft'),
    song('Paper Garden', 'Juniper Hollow', 4, 'You liked this song', 'Du hast den Song geliked'),
  ],
  [
    song('Quiet Station', 'Marlow Quist', 3, 'More by Marlow Quist', 'Mehr von Marlow Quist'),
    song('Amber Window', 'Ondine Vale', 1, 'Rarely played, a deep cut', 'Selten gespielt, ein Geheimtipp'),
    song('Winter Letter', 'The Lowtide Orchestra', 2, 'More by The Lowtide Orchestra', 'Mehr von The Lowtide Orchestra'),
    song('Little Echo', 'Juniper Hollow', 4, 'More by Juniper Hollow', 'Mehr von Juniper Hollow'),
  ],
  [
    song('Northern Lantern', 'Marlow Quist', 0, 'You play this often', 'Hörst du oft'),
    song('Salt River', 'Wanderlust Strings', 4, 'Similar to Juniper Hollow', 'Ähnlich wie Juniper Hollow'),
    song('Silver Hour', 'Velour Skies', 1, 'Similar to Ondine Vale', 'Ähnlich wie Ondine Vale'),
    song('Open Field', 'Aster Moon', 3, 'Similar to Ondine Vale', 'Ähnlich wie Ondine Vale'),
  ],
  [
    song('Neon Signal', 'Kestrel Static', 2, 'New to you', 'Neu für dich'),
    song('Copper Stair', 'Saffron Avenue', 0, 'New to you', 'Neu für dich'),
    song('Harbour Bird', 'Pale Meridian', 3, 'Similar to Velour Skies', 'Ähnlich wie Velour Skies'),
    song('Velvet Map', 'Nico Brandt Quartet', 4, 'New to you', 'Neu für dich'),
  ],
  [
    song('Distant Room', 'Tove Lindqvist-Ray', 3, 'New to you', 'Neu für dich'),
    song('Midnight Story', 'Iron Lantern', 0, 'New to you', 'Neu für dich'),
    song('Weather House', 'Coda Rook', 2, 'New to you', 'Neu für dich'),
    song('Morning Season', 'Bluebell Engine', 1, 'New to you', 'Neu für dich'),
  ],
]
