// Texts and small helpers for taking over playlists from other services.
import { m } from "./paraglide/messages.js";
import { ApiError } from "./api";

/** A friendly message for a failed import call. */
export function importErrorText(e: unknown): string {
  if (!(e instanceof ApiError)) return m.error_generic();
  switch (e.code) {
    case "unsupported_url":
      return m.pimport_err_unsupported();
    case "invalid_file":
      return m.pimport_err_file();
    case "file_too_large":
      return m.pimport_err_file_large();
    case "playlist_not_found":
      return m.pimport_err_not_found();
    case "empty_playlist":
      return m.pimport_err_empty();
    case "rate_limited":
      return m.pimport_err_rate();
    case "provider_unreachable":
      return m.pimport_err_unreachable();
    case "spotify_not_connected":
    case "account_required":
      return m.sp_err_not_connected();
    case "profile_private":
      return m.pimport_err_profile_private();
    case "profile_not_found":
      return m.pimport_err_profile_missing();
    case "sync_unsupported":
      return m.pimport_err_sync();
    default:
      return m.error_generic();
  }
}

// Which service a pasted text probably is, known without asking the server. Only for the chip while
// typing; the server decides. A new service only needs a line here to get the chip sooner.
const hints: [id: string, test: RegExp][] = [
  ["spotify", /(?:^spotify:)|(?:spotify\.com)/i],
  ["deezer", /deezer\./i],
  ["ytmusic", /youtu\.?be/i],
];

export function guessProvider(text: string): string | null {
  const t = text.trim();
  return hints.find(([, re]) => re.test(t))?.[0] ?? null;
}

/** Does the text look like a link, so it is worth asking the server about it? */
export function looksLikeLink(text: string): boolean {
  const t = text.trim();
  if (t.length < 10) return false;
  return /^[a-z]+:/i.test(t) || /^[\w-]+(\.[\w-]+)+\//.test(t) || /^[\w-]+\.[a-z]{2,}$/i.test(t);
}
