// What the settings of the Android app say and offer about its updates.
import type { NativeAppInfo } from "./player/nativeBridge";

export interface UpdateView {
  /** `waiting`: ready, and the app installs it by itself when it fits. */
  state: Exclude<NativeAppInfo["status"], "off"> | "waiting";
  button: "check" | "install";
  /** A check or download is under way. */
  busy: boolean;
}

/** For an app that installs updates itself. Null where the server offers no updates. */
export function updateView({ status, autoUpdate, allowed }: NativeAppInfo): UpdateView | null {
  if (status === "off") return null;
  return {
    state: status === "ready" && autoUpdate && allowed ? "waiting" : status,
    // Without Android's permission there is nothing to install yet.
    button: status === "ready" && allowed ? "install" : "check",
    busy: status === "checking" || status === "downloading",
  };
}

export interface BrowserUpdate {
  state: "current" | "checking" | "failed" | "available" | "downloadFailed";
  /** The newer version that can be downloaded, if there is one. */
  version?: string;
}

/** The same for an app that leaves downloading and installing to the phone. */
export function browserUpdate({ status, newVersion: version }: NativeAppInfo): BrowserUpdate | null {
  if (status === "off") return null;
  if (status === "checking") return { state: "checking", version };
  // With a version the check went well: it is the download that didn't start.
  if (status === "failed") return version ? { state: "downloadFailed", version } : { state: "failed" };
  return version ? { state: "available", version } : { state: "current" };
}

// The version whose hint was closed.
const DISMISSED = "fjolka.appUpdateHint";

/** The new version to point out; null if there is none or its hint was closed. */
export function updateToHint(info: NativeAppInfo | null): string | null {
  const version = info?.updates === "browser" ? browserUpdate(info)?.version : undefined;
  if (!version) return null;
  try {
    return localStorage.getItem(DISMISSED) === version ? null : version;
  } catch {
    return version;
  }
}

export function dismissUpdateHint(version: string) {
  try {
    localStorage.setItem(DISMISSED, version);
  } catch {
    /* private mode */
  }
}
