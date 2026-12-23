// The person's Spotify app and connection.

import { request, get } from "./http";

/** A person's Spotify app and connection. */
export interface SpotifyConnection {
  /** A Client ID is saved. */
  configured: boolean;
  clientId: string;
  connected: boolean;
  displayName: string;
  /** The address Spotify sends the person to after they agreed. */
  redirectUri: string;
  defaultRedirectUri: string;
  customRedirect: string;
}

export default {
  /** Takes a playlist over from a link, or from a CSV file when `file` is set. */
  spotifyConnection: (signal?: AbortSignal) => get<SpotifyConnection>("/api/spotify/connection", signal),
  setSpotifyApp: (clientId: string, redirectUri = "") => request<SpotifyConnection>("PUT", "/api/spotify/app", { clientId, redirectUri }),
  spotifyConnect: () => request<{ authorizeUrl: string; redirectUri: string }>("POST", "/api/spotify/connect"),
  /** Finishes the connection with the address Spotify sent the browser to. */
  spotifyCallback: (url: string) => request<SpotifyConnection>("POST", "/api/spotify/callback", { url }),
  spotifyDisconnect: () => request<void>("DELETE", "/api/spotify/connection"),
};
