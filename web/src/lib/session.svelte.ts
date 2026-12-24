// Who is signed in, and whether the app should show setup or login first.
import { api, setUnauthorizedHandler, type User } from "./api";
import { discoveryRange } from "./discoveryRange.svelte";
import { downloads } from "./downloads.svelte";
import { streaming } from "./stream.svelte";

type State = "loading" | "setup" | "login" | "ready" | "offline";

class Session {
  state = $state<State>("loading");
  user = $state<User | null>(null);

  constructor() {
    setUnauthorizedHandler(() => {
      this.user = null;
      this.state = "login";
    });
  }

  get isAdmin() {
    return this.user?.role === "admin";
  }

  async init() {
    try {
      const st = await api.authStatus();
      this.user = st.user;
      if (st.user) discoveryRange.adopt(st.user.discoveryRange);
      streaming.available = st.transcode;
      downloads.offline = st.offline === true;
      this.state = st.user ? "ready" : st.setupRequired ? "setup" : "login";
    } catch {
      this.state = "offline";
    }
  }

  async login(username: string, password: string) {
    this.user = await api.login(username, password);
    discoveryRange.adopt(this.user.discoveryRange);
    this.state = "ready";
  }

  async setup(username: string, password: string, displayName: string, setupToken: string) {
    this.user = await api.setup(username, password, displayName, setupToken);
    discoveryRange.adopt(this.user.discoveryRange);
    this.state = "ready";
  }

  async logout() {
    try {
      await api.logout();
    } finally {
      this.user = null;
      this.state = "login";
    }
  }
}

export const session = new Session();
