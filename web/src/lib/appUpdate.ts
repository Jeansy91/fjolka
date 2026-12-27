// What the Android app says and offers about its updates.
import type { NativeAppInfo } from "./player/nativeBridge";

export interface UpdateView {
  /** `waiting`: ready, and the app installs it by itself when it fits. */
  state: Exclude<NativeAppInfo["status"], "off"> | "waiting";
  button: "check" | "install";
  /** A check or download is under way. */
  busy: boolean;
}

/** For an older app that updates by itself. Null where the server offers no updates. */
export function updateView({ status, autoUpdate, allowed }: NativeAppInfo): UpdateView | null {
  if (status === "off") return null;
  return {
    state: status === "ready" && autoUpdate && allowed ? "waiting" : status,
    // Without Android's permission there is nothing to install yet.
    button: status === "ready" && allowed ? "install" : "check",
    busy: status === "checking" || status === "downloading",
  };
}

export interface TapUpdateView {
  state: Exclude<NativeAppInfo["status"], "off">;
  /** The newer version, if there is one. */
  version?: string;
  /** A check or download is under way. */
  busy: boolean;
}

/** The same for an app that installs only when asked to. */
export function tapUpdateView({ status, newVersion: version }: NativeAppInfo): TapUpdateView | null {
  if (status === "off") return null;
  return { state: status, version, busy: status === "checking" || status === "downloading" };
}

// The version whose hint was closed.
const DISMISSED = "fjolka.appUpdateHint";

/** The new version to point out; null if there is none or its hint was closed. */
export function updateToHint(info: NativeAppInfo | null): string | null {
  const version = info?.updates === "tap" ? tapUpdateView(info)?.version : undefined;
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
