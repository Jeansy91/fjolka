// Music Assistant: the server's one setup (admins).

import { request, get } from "./http";

export interface MusicAssistantState {
  configured: boolean;
  url: string;
  fjolkaUrl: string;
  /** "" if the server only knows a local address of itself. */
  suggestedFjolkaUrl: string;
  /** Checked live; "" while not configured. */
  status: "ok" | "unreachable" | "token" | "source" | "";
  /** Names. */
  players: string[];
}

export default {
  musicAssistant: () => get<MusicAssistantState>("/api/music-assistant"),
  /** An empty token keeps the stored one, as long as the url is unchanged. */
  setMusicAssistant: (body: { url: string; token: string; fjolkaUrl: string }) => request<MusicAssistantState>("PUT", "/api/music-assistant", body),
  removeMusicAssistant: () => request<void>("DELETE", "/api/music-assistant"),
};
