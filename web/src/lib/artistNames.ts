// The other names of an artist, as the artist page shows them.
import type { ArtistDetail } from "./api/library.ts";

/** How many names of a kind the line under the artist name shows; the info dialog has all. */
export const NAMES_SHOWN = 3;

/** The offline server of older Android apps leaves the fields out. */
export function artistNames(artist: Partial<Pick<ArtistDetail, "currentName" | "formerNames" | "otherNames">>) {
  return {
    current: artist.currentName ?? "",
    former: artist.formerNames ?? [],
    other: artist.otherNames ?? [],
  };
}
