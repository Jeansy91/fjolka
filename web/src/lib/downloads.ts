// Texts and small helpers for searching and downloading.
import { m } from "./paraglide/messages.js";
import type { ConnectionTest, Download, DownloadStatus, FormatInfo, ImportReason, ImportSummary, QualityProfile, Rejection, WantedAlbum } from "./api";
import { fileSize } from "./format";

/** The result of a connection test as a sentence. */
export function testMessage(t: ConnectionTest, what: "prowlarr" | "client"): string {
  if (t.ok) {
    const base = what === "prowlarr" ? m.dl_test_ok_prowlarr({ count: String(t.indexers), enabled: String(t.enabled) }) : m.dl_test_ok_client({ version: t.version ?? "" });
    const notes = (t.notes ?? []).map((n) => {
      switch (n) {
        case "category_missing":
          return m.dl_note_category_missing();
        case "nzb_key_only":
          return m.dl_note_nzb_key_only();
        case "complete_folder_missing":
          return m.dl_note_complete_folder_missing();
        case "complete_folder_unreadable":
          return m.dl_note_complete_folder_unreadable();
        case "local_path_missing":
          return m.dl_note_local_path_missing();
        case "local_path_unreadable":
          return m.dl_note_local_path_unreadable();
        case "outside_downloads":
          return m.dl_note_outside_downloads();
      }
      return "";
    });
    return [base, ...notes].filter(Boolean).join(" ");
  }
  switch (t.code) {
    case "unauthorized":
      return m.dl_test_unauthorized();
    case "not_found":
      return m.dl_test_not_found();
    case "invalid":
      return m.dl_test_invalid();
    case "secret_required":
      return m.dl_secret_required();
    case "outside_downloads":
      return m.dl_test_outside_downloads({ dirs: t.message ?? "" });
    default:
      return m.dl_test_unreachable({ message: t.message ?? "" });
  }
}

/** The positions of a profile's size slider, in percent of the usual size; 0 (no upper limit) is last. A value set through the API gets a position of its own. */
export function sizeStops(current: number): number[] {
  const stops = Array.from({ length: 11 }, (_, i) => 50 + i * 25);
  if (current !== 0 && !stops.includes(current)) stops.push(current);
  return [...stops.sort((a, b) => a - b), 0];
}

/** A profile's size limit as "FLAC up to 3.4 GB", for the cutoff or else the first allowed format; empty without a format or without a limit. */
export function sizeLimitText(p: Pick<QualityProfile, "cutoff" | "formats" | "maxSizePercent">, formats: FormatInfo[], locale: string): string {
  const format = formats.find((f) => f.code === (p.cutoff || p.formats[0]));
  if (!format || p.maxSizePercent === 0) return "";
  return m.dl_profile_max_size_line({ format: format.label, size: fileSize((format.maxAlbumBytes * p.maxSizePercent) / 100, locale) });
}

/** Why a release was rejected, in words. */
export function rejectionText(r: Rejection, locale: string): string {
  const d = r.detail ?? "";
  const [a, b] = d.split("/").map((x) => Number(x));
  switch (r.code) {
    case "wrong_artist":
      return m.dl_rej_wrong_artist();
    case "wrong_album":
      return m.dl_rej_wrong_album();
    case "discography":
      return m.dl_rej_discography();
    case "compilation":
      return m.dl_rej_compilation();
    case "live":
      return m.dl_rej_live();
    case "karaoke":
      return m.dl_rej_karaoke();
    case "format_unknown":
      return m.dl_rej_format_unknown();
    case "format_not_allowed":
      return m.dl_rej_format_not_allowed({ format: d });
    case "few_seeders":
      return m.dl_rej_few_seeders({ seeders: String(a), min: String(b) });
    case "ignored_word":
      return m.dl_rej_ignored_word({ word: d });
    case "size_small":
      return m.dl_rej_size_small({ size: fileSize(a, locale), min: fileSize(b, locale) });
    case "size_large":
      return m.dl_rej_size_large({ size: fileSize(a, locale), max: fileSize(b, locale) });
    case "blocklisted":
      return m.dl_rej_blocklisted();
    default:
      return r.code;
  }
}

export const downloadStatusText: Record<DownloadStatus, () => string> = {
  queued: () => m.dl_s_queued(),
  downloading: () => m.dl_s_downloading_plain(),
  completed: () => m.dl_s_completed(),
  importing: () => m.dl_s_importing(),
  import_blocked: () => m.dl_s_import_blocked(),
  set_aside: () => m.dl_s_set_aside(),
  failed: () => m.dl_s_failed(),
  imported: () => m.dl_s_imported(),
};

export type Tone = "ok" | "info" | "wait" | "muted";

/** The chip of a wanted album: what is happening with it. Admins see that an import needs them; members only that it is being imported. */
export function wantedChip(w: WantedAlbum, admin = false): { tone: Tone; label: string } {
  const d = w.download;
  // A release didn't fit: say so rather than that the wish is merely open.
  if (w.detail === "trying_next" && (w.status === "wanted" || w.status === "searching") && (!d || d.status === "set_aside" || d.status === "failed")) {
    return { tone: "wait", label: m.dl_s_trying_next() };
  }
  if (w.upgrade && w.status === "wanted" && !d) return { tone: "info", label: m.dl_s_upgrade() };
  if (d && w.status !== "failed") {
    switch (d.status) {
      case "queued":
        return { tone: "wait", label: m.dl_s_queued() };
      case "downloading":
        return { tone: "wait", label: progressKnown(d) ? m.dl_s_downloading({ percent: String(Math.round(d.progress * 100)) }) : m.dl_s_downloading_plain() };
      case "completed":
        return { tone: "ok", label: m.dl_s_completed() };
      case "importing":
        return { tone: "wait", label: m.dl_s_importing() };
      case "import_blocked":
        return admin ? { tone: "info", label: m.dl_s_import_blocked() } : { tone: "wait", label: m.dl_s_importing() };
      case "imported":
        return { tone: "ok", label: m.dl_s_imported() };
    }
  }
  switch (w.status) {
    case "searching":
      return { tone: "wait", label: m.dl_s_searching() };
    case "imported":
      return { tone: "ok", label: m.dl_s_imported() };
    case "failed":
      return { tone: "muted", label: w.detail === "cancelled" ? m.dl_s_cancelled() : m.dl_s_failed() };
    case "downloading":
      return { tone: "wait", label: m.dl_s_queued() };
  }
  switch (w.detail) {
    case "no_results":
      return { tone: "info", label: m.dl_s_no_results() };
    case "only_rejected":
      return { tone: "info", label: m.dl_s_only_rejected() };
    case "only_incomplete":
      return { tone: "info", label: m.dl_s_only_incomplete() };
    case "search_error":
      return { tone: "muted", label: m.dl_s_search_error() };
    case "send_failed":
      return { tone: "muted", label: m.dl_s_send_failed() };
    case "not_configured":
      return { tone: "muted", label: m.dl_s_not_configured() };
    case "download_failed":
      return { tone: "info", label: m.dl_s_download_failed() };
    case "waits_for_album":
      return { tone: "info", label: m.dl_s_waits_for_album() };
  }
  return { tone: "info", label: m.req_status_wanted() };
}

/** Seconds as "12 min", "1 h 05 min"; empty when unknown. */
export function etaText(seconds: number): string {
  if (!(seconds > 0)) return "";
  const h = Math.floor(seconds / 3600);
  const min = Math.ceil((seconds % 3600) / 60);
  if (h >= 24) return "";
  return h > 0 ? `${h} h ${String(min).padStart(2, "0")} min` : `${Math.max(1, min)} min`;
}

/** False when the client can't tell how far a download is (SABnzbd with the NZB key): the progress is then below 0. */
export const progressKnown = (d: Pick<Download, "progress">) => d.progress >= 0;

/** True for downloads that still change. */
export const isLive = (d: Pick<Download, "status">) => d.status === "queued" || d.status === "downloading";

/** True for downloads that are done downloading but not in the library yet. */
export const isImporting = (d: Pick<Download, "status">) => d.status === "completed" || d.status === "importing" || d.status === "import_blocked";

/** The reason an import waits, in words. */
export function importReasonText(r: ImportReason): string {
  const n = String(r.n ?? 0);
  switch (r.code) {
    case "outside_downloads":
      return m.imp_r_outside_downloads({ dirs: r.detail ?? "" });
    case "source_missing":
      return m.imp_r_source_missing({ path: r.detail ?? "" });
    case "no_audio":
      return m.imp_r_no_audio({ n });
    case "unreadable":
      return m.imp_r_unreadable({ files: r.detail ?? "" });
    case "offline":
      return m.imp_r_offline();
    case "no_release":
      return m.imp_r_no_release();
    case "no_lengths":
      return m.imp_r_no_lengths();
    case "low_confidence":
      return m.imp_r_low_confidence({ percent: n });
    case "missing_tracks":
      return m.imp_r_missing_tracks({ n });
    case "extra_files":
      return m.imp_r_extra_files({ n });
    case "disc_mismatch":
      return m.imp_r_disc_mismatch();
    case "already_in_library":
      return m.imp_r_already_in_library();
    case "target_exists":
      return m.imp_r_target_exists({ path: r.detail ?? "" });
    case "template_conflict":
      return m.imp_r_template_conflict({ path: r.detail ?? "" });
    case "write_failed":
      return m.imp_r_write_failed({ detail: r.detail ?? "" });
    case "wrong_release":
      return m.imp_r_wrong_release();
    case "bad_template":
      return m.imp_r_bad_template({ detail: r.detail ?? "" });
    case "fewer_tracks": {
      const [old = "?", now = "?"] = (r.detail ?? "").split(">");
      return m.imp_r_fewer_tracks({ old, new: now });
    }
    case "not_better":
      return m.imp_r_not_better({ detail: (r.detail ?? "").split(">").map(formatLabel).join(" → ") });
    case "upgrade_unsafe":
      return m.imp_r_upgrade_unsafe({ detail: r.detail ?? "" });
    default:
      return m.imp_r_other({ code: r.code });
  }
}

/** Why a finished download hasn't been imported yet (admins; a code in the download's `error`). */
export function importErrorText(code: string): string {
  switch (code) {
    case "library_not_writable":
      return m.imp_error_library_not_writable();
    case "library_missing":
      return m.imp_error_library_missing();
    case "musicbrainz_unavailable":
      return m.imp_error_musicbrainz_unavailable();
    default:
      return m.imp_error_other();
  }
}

/** Milliseconds as "4:44". */
export function lengthText(ms?: number): string {
  if (!ms || ms <= 0) return "";
  const total = Math.round(ms / 1000);
  return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, "0")}`;
}

/** What an import did besides placing the files, as short phrases. */
const formatNames: Record<string, string> = {
  flac24: "FLAC 24-bit", flac: "FLAC", alac: "ALAC", mp3_320: "MP3 320", mp3_v0: "MP3 V0", mp3_256: "MP3 256",
  aac_256: "AAC 256", mp3_v2: "MP3 V2", aac: "AAC", ogg: "Ogg Vorbis / Opus", mp3: "MP3",
};
const formatLabel = (code: string) => formatNames[code] ?? code;

export function importSummaryParts(s?: ImportSummary): string[] {
  if (!s) return [];
  const out: string[] = [];
  if (s.cover === "folder") out.push(m.imp_sum_cover_folder());
  else if (s.cover === "embedded") out.push(m.imp_sum_cover_embedded());
  else if (s.cover === "both") out.push(m.imp_sum_cover_both());
  if (s.upgrade) out.push(m.imp_sum_upgrade({ from: s.upgrade.from ? formatLabel(s.upgrade.from) : "?", to: s.upgrade.to ? formatLabel(s.upgrade.to) : "?" }));
  if (s.tagsCleaned > 0) out.push(m.imp_sum_tags({ n: String(s.tagsCleaned) }));
  const l = s.lyrics;
  if (l && l.written + l.have > 0) out.push(m.imp_sum_lyrics({ found: String(l.written + l.have), total: String(s.files) }));
  return out;
}
