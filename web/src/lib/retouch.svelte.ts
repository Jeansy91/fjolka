// Whether the optional retouch service is configured and answering. Only
// admins ask; the album menu and the administration show the controls when it is.
import { api, type RetouchStatus } from "./api";

class Retouch {
  status = $state<RetouchStatus | null>(null);
  private loading: Promise<void> | null = null;

  /** True when "Remove logo" can be offered. */
  get ready() {
    return !!this.status?.enabled && this.status.available;
  }

  /** Fetches the status once per page load; `force` asks again. */
  load(force = false): Promise<void> {
    if (this.loading && !force) return this.loading;
    this.loading = api
      .retouchStatus()
      .then((s) => {
        this.status = s;
      })
      .catch(() => {
        this.loading = null;
      });
    return this.loading;
  }
}

export const retouch = new Retouch();
