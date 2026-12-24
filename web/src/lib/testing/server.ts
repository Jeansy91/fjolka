// The Fjolka server behind `fetch`: answers the routes the player uses, keeps
// a log of requests and lets a test replace any answer.
import type { CastLast, CastSession, Track } from "../api/index.ts";

export interface Request {
  method: string;
  path: string;
  query: URLSearchParams;
  body: any;
  signal?: AbortSignal;
  priority?: string;
  cache?: string;
}

/** A song; ids are also used for the artist and album unless given. */
export function track(id: number, over: Partial<Track> = {}): Track {
  return {
    id,
    title: `Song ${id}`,
    artist: { id, name: `Artist ${id}` },
    album: { id, name: `Album ${id}` },
    discNo: 1,
    trackNo: id,
    durationMs: 200_000,
    format: "mp3",
    bitrate: 320,
    hasCover: true,
    coverRev: 1,
    liked: false,
    disliked: false,
    lossless: false,
    ...over,
  };
}

export const tracks = (...ids: number[]) => ids.map((id) => track(id));

type Handler = (request: Request) => unknown;

/** Thrown (or returned) by a handler to answer with an error status. */
export class Failure {
  status: number;
  code?: string;
  constructor(status: number, code?: string) {
    this.status = status;
    this.code = code;
  }
}

/** A stream whose bytes the test sends when it likes. */
export function slowStream(headers: Record<string, string> = {}) {
  let controller!: ReadableStreamDefaultController<Uint8Array>;
  const body = new ReadableStream<Uint8Array>({ start: (c) => void (controller = c) }, { highWaterMark: 0 });
  return {
    response: new Response(body, { headers: { "Content-Type": "audio/mpeg", ...headers } }),
    send: (bytes = 1000) => controller.enqueue(new Uint8Array(bytes)),
    end: () => controller.close(),
    break: () => controller.error(new TypeError("network error")),
  };
}

const refuse = ({ status, code }: Failure) => new Response(JSON.stringify({ error: "failed", code }), { status });

export class FakeServer {
  requests: Request[] = [];
  /** Songs the lookup knows. */
  library = new Map<number, Track>();
  history: { track: Track; startedAt: string; skipped: boolean }[] = [];
  /** The session the server casts, or null. */
  session: CastSession | null = null;
  /** What taking the session back answers. */
  last: CastLast | undefined;
  private overrides = new Map<string, Handler>();

  add(...list: Track[]) {
    for (const t of list) this.library.set(t.id, t);
  }

  /** Replace the answer of a route, e.g. "GET /api/radio". */
  on(route: string, handler: Handler) {
    this.overrides.set(route, handler);
  }

  sent(route: string): Request[] {
    return this.requests.filter((r) => `${r.method} ${r.path}` === route);
  }
  /** The bodies of the play reports sent with fetch. */
  get plays(): any[] {
    return this.sent("POST /api/plays").map((r) => r.body);
  }
  /** The commands to the server's session, as [action, value]. */
  get commands(): [string, number?][] {
    return this.sent("POST /api/cast/player/command").map((r) => (r.body.value === undefined ? [r.body.action] : [r.body.action, r.body.value]));
  }

  /** A session as the server would report it. */
  makeSession(list: Track[], over: Partial<CastSession> = {}): CastSession {
    this.add(...list);
    return {
      deviceId: "kitchen",
      deviceName: "Kitchen",
      status: "playing",
      index: 0,
      position: 0,
      duration: 200,
      volume: 0.5,
      muted: false,
      queueVersion: 1,
      context: "",
      updatedAt: new Date().toISOString(),
      tracks: list,
      keys: list.map((_, i) => i + 1),
      ...over,
    };
  }

  private answer(r: Request): unknown {
    const route = `${r.method} ${r.path}`;
    const override = this.overrides.get(route);
    if (override) return override(r);
    if (/^(PUT|DELETE) \/api\/(likes|dislikes)\/\d+$/.test(route)) return undefined;
    if (r.method === "GET" && /^\/api\/tracks\/\d+\/stream$/.test(r.path)) {
      return new Response(new Uint8Array(1000), { headers: { "Content-Type": r.query.has("format") ? "audio/mpeg" : "audio/flac" } });
    }
    switch (route) {
      case "GET /api/plays":
        return { items: this.history };
      case "POST /api/plays":
        return undefined;
      case "POST /api/tracks/lookup":
        return { items: (r.body.ids as number[]).flatMap((id) => this.library.get(id) ?? []) };
      case "GET /api/auth/status":
        return { user: { id: 1 } };
      case "GET /api/cast/config":
        return { appId: "" };
      case "POST /api/cast/session":
        return { token: "token", expiresAt: new Date(Date.now() + 86_400_000).toISOString() };
      case "GET /api/cast/player": {
        if (!this.session || r.query.has("queue")) return { session: this.session };
        const { tracks: _, keys: __, ...light } = this.session;
        return { session: light };
      }
      case "PUT /api/cast/player": {
        const b = r.body;
        this.session = this.makeSession(
          (b.trackIds as number[]).map((id) => this.library.get(id) ?? track(id)),
          {
            deviceId: b.deviceId,
            keys: b.keys,
            index: b.index,
            position: b.position,
            status: b.play ? "playing" : "paused",
            queueVersion: (this.session?.queueVersion ?? 0) + 1,
            context: b.context,
            startedAt: b.startedAt,
            listenedMs: b.listenedMs,
          },
        );
        return { session: this.session };
      }
      case "PUT /api/cast/player/queue": {
        const b = r.body;
        if (!this.session) return new Failure(409, "stale");
        this.session = {
          ...this.session,
          tracks: (b.trackIds as number[]).map((id) => this.library.get(id) ?? track(id)),
          keys: b.keys,
          index: b.index,
          queueVersion: this.session.queueVersion + 1,
        };
        return { session: this.session };
      }
      case "POST /api/cast/player/command": {
        const { action, value } = r.body;
        const s = this.session;
        if (action === "stop") {
          this.session = null;
          return { session: null, last: this.last };
        }
        if (s) {
          if (action === "play") this.session = { ...s, status: "playing" };
          if (action === "pause") this.session = { ...s, status: "paused" };
          // Past the last song the session stays on it, paused.
          if (action === "next") this.session = s.index + 1 < s.keys!.length ? { ...s, index: s.index + 1, position: 0 } : { ...s, status: "paused", position: 0 };
          if (action === "previous") this.session = { ...s, index: Math.max(s.index - 1, 0), position: 0 };
          if (action === "jump") this.session = { ...s, index: value, position: 0, status: "playing" };
          if (action === "seek") this.session = { ...s, position: value };
          if (action === "volume") this.session = { ...s, volume: value };
        }
        return { session: this.session };
      }
    }
    return new Failure(404);
  }

  fetch = async (input: string, init: RequestInit = {}): Promise<Response> => {
    const url = new URL(input, "http://fjolka.test");
    const request: Request = {
      method: init.method ?? "GET",
      path: url.pathname,
      query: url.searchParams,
      body: typeof init.body === "string" ? JSON.parse(init.body) : undefined,
      signal: init.signal ?? undefined,
      priority: init.priority,
      cache: init.cache,
    };
    this.requests.push(request);
    let result: unknown;
    try {
      result = await this.answer(request);
    } catch (e) {
      if (e instanceof Failure) return refuse(e);
      throw e;
    }
    if (result instanceof Failure) return refuse(result);
    if (result instanceof Response) return result;
    if (result === undefined) return new Response(null, { status: 204 });
    return new Response(JSON.stringify(result), { status: 200 });
  };
}
