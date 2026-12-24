// What the settings of the Android app say and offer about its updates.
import type { NativeAppInfo } from "./player/nativeBridge";

export interface UpdateView {
  /** `waiting`: ready, and the app installs it by itself when it fits. */
  state: Exclude<NativeAppInfo["status"], "off"> | "waiting";
  button: "check" | "install";
  /** A check or download is under way. */
  busy: boolean;
}

/** Null where the server offers no updates. */
export function updateView({ status, autoUpdate, allowed }: NativeAppInfo): UpdateView | null {
  if (status === "off") return null;
  return {
    state: status === "ready" && autoUpdate && allowed ? "waiting" : status,
    // Without Android's permission there is nothing to install yet.
    button: status === "ready" && allowed ? "install" : "check",
    busy: status === "checking" || status === "downloading",
  };
}
