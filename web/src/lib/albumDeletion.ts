// Deleting albums and bringing them back: what a refusal means, and what has to
// be forgotten afterwards.
import { ApiError } from "./api";
import { downloads } from "./downloads.svelte";
import { m } from "./paraglide/messages.js";
import { clearSearchCaches } from "./searchCache.svelte";

/** Why deleting failed, as text for the person. A 404 means the album is gone already. */
export function deleteProblem(e: unknown): string {
  if (e instanceof ApiError && e.status === 404) return m.album_delete_gone();
  return refusal(e);
}

/** Why restoring failed. `gone`: there is nothing left to restore, so the list is out of date. */
export function restoreProblem(e: unknown): { text: string; gone: boolean } {
  if (e instanceof ApiError) {
    if (e.code === "already_there") return { text: m.album_restore_already_there(), gone: true };
    if (e.code === "nothing_to_do" || e.status === 404) return { text: m.cl_singles_restore_gone(), gone: true };
  }
  return { text: refusal(e), gone: false };
}

function refusal(e: unknown): string {
  const code = e instanceof ApiError ? e.code : undefined;
  if (code === "busy") return m.cl_err_busy();
  if (code === "scan_running") return m.cl_err_scan_running();
  if (code === "library_not_writable" || code === "library_not_found") return m.cl_err_library();
  if (code === "file_problem") return m.album_delete_file_problem();
  return m.cl_err_generic();
}

/** The library changed: results kept from before must not be shown again. */
export function libraryChanged() {
  clearSearchCaches();
  downloads.refresh();
}
