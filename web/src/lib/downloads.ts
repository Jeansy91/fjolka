// Texts and small helpers for searching and downloading.
import { m } from "./paraglide/messages.js";
import type { ConnectionTest, Download, DownloadStatus, Rejection, WantedAlbum } from "./api";
import { fileSize } from "./format";

/** The result of a connection test as a sentence. */
export function testMessage(t: ConnectionTest, what: "prowlarr" | "client"): string {
  if (t.ok) {
    const base = what === "prowlarr" ? m.dl_test_ok_prowlarr({ count: String(t.indexers), enabled: String(t.enabled) }) : m.dl_test_ok_client({ version: t.version ?? "" });
    const notes = (t.notes ?? []).map((n) => (n === "category_missing" ? m.dl_note_category_missing() : ""));
    return [base, ...notes].filter(Boolean).join(" ");
  }
  switch (t.code) {
    case "unauthorized":
      return m.dl_test_unauthorized();
    case "not_found":
      return m.dl_test_not_found();
    case "invalid":
      return m.dl_test_invalid();
    default:
      return m.dl_test_unreachable({ message: t.message ?? "" });
  }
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
  failed: () => m.dl_s_failed(),
  imported: () => m.dl_s_imported(),
};

export type Tone = "ok" | "info" | "wait" | "muted";

/** The chip of a wanted album: what is happening with it. */
export function wantedChip(w: WantedAlbum): { tone: Tone; label: string } {
  const d = w.download;
  if (d && w.status !== "failed") {
    switch (d.status) {
      case "queued":
        return { tone: "wait", label: m.dl_s_queued() };
      case "downloading":
        return { tone: "wait", label: m.dl_s_downloading({ percent: String(Math.round(d.progress * 100)) }) };
      case "completed":
        return { tone: "ok", label: m.dl_s_completed() };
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
    case "search_error":
      return { tone: "muted", label: m.dl_s_search_error() };
    case "send_failed":
      return { tone: "muted", label: m.dl_s_send_failed() };
    case "not_configured":
      return { tone: "muted", label: m.dl_s_not_configured() };
    case "download_failed":
      return { tone: "info", label: m.dl_s_download_failed() };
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

/** True for downloads that still change. */
export const isLive = (d: Pick<Download, "status">) => d.status === "queued" || d.status === "downloading";
