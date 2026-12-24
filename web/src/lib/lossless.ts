// The texts of the badge for lossless music.

/** The values all songs of an album share; null where they differ or are unknown. */
export function commonQuality(tracks: readonly { bitDepth: number | null; sampleRate: number | null }[]): { bitDepth: number | null; sampleRate: number | null } {
  const shared = (key: "bitDepth" | "sampleRate") => (tracks.every((t) => t[key] === tracks[0][key]) ? (tracks[0]?.[key] ?? null) : null);
  return { bitDepth: shared("bitDepth"), sampleRate: shared("sampleRate") };
}

/**
 * The details of a lossless file, such as "FLAC, 24 Bit / 96 kHz"; unknown parts
 * are left out. A "mixed" type has no name of its own, so it may be empty.
 * `bits` words the bit depth in the UI language.
 */
export function losslessDetail(
  type: string,
  bitDepth: number | null | undefined,
  sampleRate: number | null | undefined,
  locale: string,
  bits: (n: number) => string,
): string {
  const quality = [
    bitDepth ? bits(bitDepth) : "",
    sampleRate ? `${new Intl.NumberFormat(locale, { maximumFractionDigits: 3 }).format(sampleRate / 1000)} kHz` : "",
  ]
    .filter(Boolean)
    .join(" / ");
  return [type === "mixed" ? "" : type, quality].filter(Boolean).join(", ");
}
