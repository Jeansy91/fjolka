// Whether to point someone in an Android browser to the app.
const DISMISSED = "fjolka.appHint";

type Browser = { userAgent: string; userAgentData?: { platform?: string } };

export function isAndroid(browser: Browser): boolean {
  return browser.userAgentData?.platform === "Android" || /Android/.test(browser.userAgent);
}

export function hintDismissed(): boolean {
  try {
    return localStorage.getItem(DISMISSED) !== null;
  } catch {
    return false;
  }
}

/** For good, in this browser. */
export function dismissHint() {
  try {
    localStorage.setItem(DISMISSED, "1");
  } catch {
    /* private mode */
  }
}

/** The server is only asked where a hint could follow. `app` answers null without one. */
export async function wantsHint(browser: Browser, inApp: boolean, app: () => Promise<unknown>): Promise<boolean> {
  if (inApp || !isAndroid(browser) || hintDismissed()) return false;
  try {
    return !!(await app());
  } catch {
    return false;
  }
}
