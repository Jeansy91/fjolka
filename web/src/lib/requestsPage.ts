// The layout of the wishes page: its tabs, the groups of each tab and their
// addresses. Pure, so it can be tested without the page.

export type RequestsTab = "albums" | "artists" | "history";
export type RequestsGroup = "waiting" | "failed" | "loading" | "searching" | "arrivals" | "upcoming" | "new" | "monitored" | "mine" | "downloads";

/** The tab each group belongs to; its group view lives at /requests/<group>. */
export const groupTab: Record<RequestsGroup, RequestsTab> = {
  waiting: "albums",
  failed: "albums",
  loading: "albums",
  searching: "albums",
  arrivals: "albums",
  upcoming: "albums",
  new: "albums",
  monitored: "artists",
  mine: "history",
  downloads: "history",
};

export const tabPath = (tab: RequestsTab) => (tab === "albums" ? "/requests" : `/requests/${tab}`);
export const groupPath = (group: RequestsGroup) => `/requests/${group}`;

/** What /requests/<name> shows; null when there is no such page. */
export function requestsPage(name: string | undefined): { tab: RequestsTab; group: RequestsGroup | null } | null {
  if (name === undefined) return { tab: "albums", group: null };
  if (name === "artists" || name === "history") return { tab: name, group: null };
  if (!Object.hasOwn(groupTab, name)) return null;
  const group = name as RequestsGroup;
  return { tab: groupTab[group], group };
}

// Names of former tabs; an empty one is the start of the page.
const renamed: Record<string, string> = { wishes: "", albums: "", wanted: "searching", releases: "new" };

/** Old links (former tabs and ?tab=…) lead to where that is now. */
export function movedRequests(path: string): string {
  const url = new URL(path, "http://local");
  const match = /^\/requests(?:\/([a-z]+))?\/?$/.exec(url.pathname);
  if (!match) return path;
  const name = match[1] ?? url.searchParams.get("tab");
  if (!name) return path;
  const now = Object.hasOwn(renamed, name) ? renamed[name] : name;
  if (match[1] === now) return path;
  url.searchParams.delete("tab");
  return `/requests${now ? `/${encodeURIComponent(now)}` : ""}${url.search}${url.hash}`;
}

/** Rows a group shows in the overview; the monitored artists get two columns of five. */
export const OVERVIEW_LIMIT = 5;
export const MONITORED_LIMIT = 10;

/** Shares `limit` rows among lists of these lengths, the first ones first. */
export function splitLimit(totals: number[], limit: number): number[] {
  return totals.map((total) => {
    const take = Math.min(total, limit);
    limit -= take;
    return take;
  });
}

/** The two columns of a tab's overview (on narrow screens the left one comes first). */
export function tabColumns(tab: RequestsTab, admin: boolean): [RequestsGroup[], RequestsGroup[]] {
  switch (tab) {
    case "albums":
      // Admins find the failed albums among what waits for them.
      return [admin ? ["waiting", "loading", "searching"] : ["waiting", "failed", "loading", "searching"], ["arrivals", "upcoming", "new"]];
    case "artists":
      return [["monitored"], []];
    case "history":
      return [["mine"], ["downloads"]];
  }
}

export type ListKey = "pending" | "imports" | "failed" | "loading" | "searching" | "arrivals" | "upcoming" | "recent" | "monitored" | "mine" | "downloads";

/** The lists a group is made of. */
export function groupLists(group: RequestsGroup, admin: boolean): ListKey[] {
  if (group === "waiting") return admin ? ["pending", "imports", "failed"] : ["pending"];
  return [group === "new" ? "recent" : group];
}
