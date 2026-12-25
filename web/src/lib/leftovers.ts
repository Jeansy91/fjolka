// Texts for the music found in the downloads folder.
import { m } from "./paraglide/messages.js";
import { ApiError, type ImportReason, type LeftoverItem } from "./api";
import { importErrorText, importReasonText } from "./downloads";

export const leftoverAlbum = (it: LeftoverItem) => it.match?.album || it.album || m.lo_unknown_album();
export const leftoverArtist = (it: LeftoverItem) => it.match?.artist || it.artist || m.lo_unknown_artist();
export const leftoverName = (it: LeftoverItem) => `${leftoverArtist(it)} – ${leftoverAlbum(it)}`;
export const trackCount = (n: number) => (n === 1 ? m.lo_tracks_one() : m.lo_tracks({ n: String(n) }));

/** The folder of an item; the root is named when there is more than one, or for loose files. */
export function leftoverPath(it: LeftoverItem, manyRoots: boolean): string {
  if (!it.dir) return m.lo_loose({ root: it.root });
  return manyRoots ? `${it.root}/${it.dir}` : it.dir;
}

export const leftoverReason = (r: ImportReason) => (r.code === "already_in_library" ? m.lo_r_already_in_library() : importReasonText(r));

export function leftoverErrorText(code: string): string {
  switch (code) {
    case "changed":
      return m.lo_e_changed();
    case "in_use":
      return m.lo_e_in_use();
    case "client_unreachable":
      return m.lo_e_client_unreachable();
    case "interrupted":
      return m.lo_e_interrupted();
    case "not_covered":
      return m.lo_e_not_covered();
    case "move_failed":
      return m.lo_e_move_failed();
    case "exists":
      return m.lo_e_exists();
    case "downloads_not_writable":
      return m.lo_err_downloads_not_writable();
    default:
      return importErrorText(code);
  }
}

/** A failed request as a sentence. */
export function leftoverFailure(e: unknown): string {
  // fetch failed, or a proxy answered for a server that is down or restarting.
  if (e instanceof TypeError || (e instanceof ApiError && !e.code && e.status >= 502 && e.status <= 504)) return m.lo_err_unreachable();
  switch (e instanceof ApiError ? e.code : "") {
    case "musicbrainz_unavailable":
      return m.lo_err_musicbrainz();
    case "changed":
      return m.lo_e_changed();
    case "in_use":
      return m.lo_e_in_use();
    case "client_unreachable":
      return m.lo_e_client_unreachable();
    case "downloads_not_found":
      return m.lo_state_downloads_not_found();
    case "not_found":
      return m.lo_err_not_found();
    case "bad_id":
      return m.lo_err_bad_id();
    case "busy":
      return m.lo_err_busy();
    case "offline":
      return m.lo_err_offline();
    case "no_downloads_dir":
      return m.lo_err_no_downloads_dir();
    case "downloads_not_writable":
      return m.lo_err_downloads_not_writable();
    case "library_not_writable":
      return m.lo_err_library_not_writable();
    case "library_not_found":
      return m.lo_err_library_not_found();
    case "nothing_to_do":
      return m.lo_err_nothing_to_do();
    default:
      return m.error_generic();
  }
}
