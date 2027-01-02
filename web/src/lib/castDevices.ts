// The Chromecasts of the server and those the Android app found on the phone's
// network, as one list.
import type { CastDevice } from "./api";
import type { FoundDevice } from "./player/nativeBridge";

export interface ListedDevice extends CastDevice {
  /**
   * The server has to be given this address before it can play there: only the
   * app found the device, or it moved since it was added by hand. Also set if it
   * was added without a model, which the server then learns.
   */
  addAt?: string;
}

/** `now`, followed by those of `before` that aren't in it. */
export function joinFound(now: FoundDevice[], before: FoundDevice[]): FoundDevice[] {
  const ids = new Set(now.map((d) => d.id));
  return [...now, ...before.filter((d) => !ids.has(d.id))];
}

const isIPv4 = (host: string) => /^(\d{1,3}\.){3}\d{1,3}$/.test(host);

// The server's entry for a found device. One added while the device didn't say
// what it is has no model; the app knows it.
function matchedEntry(d: CastDevice, f: FoundDevice, admin: boolean): ListedDevice {
  const unknown = !d.model && !!f.model;
  const entry = unknown ? { ...d, model: f.model, kind: f.kind } : d;
  // Not for a name: that follows the device by itself.
  if (!admin || !d.manual || !d.host || !isIPv4(d.host) || (!unknown && d.host === f.host)) return entry;
  return { ...entry, addAt: f.host };
}

/**
 * Each device once: a found one is the server's with the same ID, else with the
 * same address, and the server's entry wins. Only admins may add devices, so
 * only they see what the server doesn't have. The server leaves a Chromecast out
 * when Music Assistant has it as a player: such a found one stays out too, told
 * by the address (sent to admins) or else the name.
 */
export function mergeCastDevices(server: CastDevice[], found: FoundDevice[], admin: boolean): ListedDevice[] {
  const list: ListedDevice[] = [...server];
  const at = new Map(server.map((d, i) => [d.id, i]));
  const matched = new Set<number>();
  const rest: FoundDevice[] = [];
  for (const f of found) {
    const i = at.get(f.id);
    if (i === undefined) {
      rest.push(f);
      continue;
    }
    matched.add(i);
    list[i] = matchedEntry(server[i], f, admin);
  }
  for (const f of rest) {
    const i = server.findIndex((d, i) => !matched.has(i) && !d.via && d.host === f.host);
    if (i >= 0) {
      matched.add(i);
      list[i] = matchedEntry(server[i], f, admin);
    } else if (admin && !list.some((d) => d.id === f.id || d.addAt === f.host || (d.via && (d.host === f.host || d.name === f.name)))) {
      list.push({ id: f.id, name: f.name, model: f.model, kind: f.kind, manual: false, inUse: false, addAt: f.host });
    }
  }
  return list;
}
