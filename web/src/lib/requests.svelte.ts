// Making a wish: one place for the request call, its messages and the quota.
import { m } from "./paraglide/messages.js";
import { api, ApiError, type AcqRequest, type RequestsInfo } from "./api";
import { prefs } from "./prefs.svelte";
import { toast } from "./toast.svelte";

const CONFIGURED_KEY = "fjolka.downloadsConfigured";

function storedConfigured(): boolean | null {
  try {
    const v = localStorage.getItem(CONFIGURED_KEY);
    return v === "true" ? true : v === "false" ? false : null;
  } catch {
    return null;
  }
}

class Requests {
  /**
   * Whether the server has Prowlarr and a download client; null if never learned.
   * Stored, so the navigation doesn't flicker on start. It is the same for
   * everybody on the server, so it isn't kept per person.
   */
  configured = $state<boolean | null>(storedConfigured());

  /** Music outside the library can be had: what shows the parts of the app made for that. */
  get usable(): boolean {
    return this.configured === true;
  }

  /** Rules and quota of the signed-in person; null until loaded. */
  info = $state<RequestsInfo | null>(null);

  async loadInfo() {
    try {
      this.info = await api.requestsInfo();
    } catch {
      /* the page works without; request buttons then fail with a message */
      return;
    }
    this.configured = this.info.downloadsConfigured;
    try {
      localStorage.setItem(CONFIGURED_KEY, String(this.configured));
    } catch {
      /* private mode */
    }
  }

  /** Text for a failed request call. */
  errorText(e: unknown): string {
    if (!(e instanceof ApiError)) return m.error_generic();
    switch (e.code) {
      case "already_in_library":
        return m.req_err_in_library();
      case "already_wanted":
        return m.req_err_wanted();
      case "already_requested":
        return m.req_err_requested();
      case "already_monitored":
        return m.req_err_monitored();
      case "quota_exceeded":
        return m.req_err_quota({ limit: String(e.data?.limit ?? this.info?.weeklyQuota ?? "") });
      case "offline":
        return m.req_err_offline();
      case "unavailable":
        return m.req_err_unavailable();
      default:
        return m.error_generic();
    }
  }

  /**
   * Asks for an album or an artist and tells the person what happened.
   * Returns the request, or null when it was refused (the reason is shown).
   * `past` also wants the older albums of an artist.
   */
  async submit(kind: "album" | "artist", mbid: string, title: string, past = false): Promise<AcqRequest | null> {
    try {
      const req = await api.createRequest(kind, mbid, past);
      const done = req.status === "approved";
      toast.show(
        kind === "album"
          ? done
            ? m.req_done_wanted({ title })
            : m.req_done_pending({ title })
          : done
            ? past
              ? m.req_done_monitor_past({ name: title })
              : m.req_done_monitor({ name: title })
            : m.req_done_monitor_pending({ name: title }),
      );
      this.loadInfo();
      return req;
    } catch (e) {
      toast.show(this.errorText(e));
      if (e instanceof ApiError && e.status === 429) this.loadInfo();
      return null;
    }
  }

  /** One line about the rules for the signed-in person. */
  ruleText(admin: boolean): string {
    const i = this.info;
    if (!i) return "";
    if (admin) return m.req_rule_admin();
    const parts: string[] = [i.approval === "never" ? m.req_rule_never() : m.req_rule_always()];
    if (i.weeklyQuota > 0) {
      parts.push(
        i.remaining > 0 || !i.resetsAt
          ? m.req_quota_left({ remaining: String(i.remaining), limit: String(i.weeklyQuota) })
          : m.req_quota_used_up({
              limit: String(i.weeklyQuota),
              date: new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }).format(new Date(i.resetsAt)),
            }),
      );
    }
    return parts.join(" ");
  }
}

export const requests = new Requests();
