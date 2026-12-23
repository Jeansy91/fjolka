// The weekly list of albums that are not in the library, shared by the picks
// card and the row on Discover, so a wish made in one shows in the other.
import { api, ApiError, type AcqStatus, type WeeklyItem, type WeeklyList } from "./api";
import { requests } from "./requests.svelte";
import { session } from "./session.svelte";

class Weekly {
  data = $state<WeeklyList | null>(null);
  phase = $state<"loading" | "ok" | "failed" | "hidden">("loading");
  private user: number | undefined;
  private running: Promise<void> | null = null;

  /**
   * Fetches the list again; calls made while one is under way share it. The
   * promise never rejects. It waits for the request rules as well, which say
   * whether the server does online lookups.
   */
  load(): Promise<void> {
    const user = session.user?.id;
    if (user !== this.user) {
      this.user = user;
      this.data = null;
      this.phase = "loading";
      this.running = null;
    }
    if (this.running) return this.running;
    const info = requests.loadInfo();
    const list = api
      .weekly()
      .then((r) => {
        if (user !== this.user) return;
        this.data = r;
        this.phase = "ok";
      })
      .catch((e) => {
        if (user !== this.user) return;
        this.phase = e instanceof ApiError && e.status === 404 ? "hidden" : "failed";
      });
    const run: Promise<void> = Promise.all([list, info]).then(() => {
      if (this.running === run) this.running = null;
    });
    this.running = run;
    return run;
  }

  /** After a wish: `item` and its counterpart in a newer list show the new status. */
  setStatus(item: WeeklyItem, status: AcqStatus) {
    item.status = status;
    const current = this.find(item.mbid);
    if (current) current.status = status;
  }

  find(mbid: string): WeeklyItem | undefined {
    return this.data?.items.find((i) => i.mbid === mbid);
  }
}

export const weekly = new Weekly();
