// Account, people and the personal settings.

import { ApiError, request, get } from "./http";

export type Role = "admin" | "user";

export interface User {
  id: number;
  username: string;
  displayName: string;
  role: Role;
  createdAt: string;
  lastLoginAt: string | null;
  /** How far radios and mixes go from your taste, 0 (favourites) to 4 (uncharted). */
  discoveryRange: number;
  /** Suggestions mixed into playlists: 0 off, 1 few, 2 some, 3 many. */
  playlistBlend: number;
  /** Load new music for the mixes automatically; only has an effect where RequestsInfo.autoFetch is true. */
  discoveryFetch: boolean;
  /** Revision of the profile picture, part of its URL; 0 when there is none. */
  avatarRev: number;
  /** Only in the list of people: signs in with a second factor. */
  twoFactor?: boolean;
  /** Only in the list of people: number of passkeys. */
  passkeys?: number;
}

/** Where the profile picture of someone with `avatarRev > 0` is. */
export const avatarUrl = (u: { id: number; avatarRev: number }) => `/api/users/${u.id}/avatar?v=${u.avatarRev}`;

export interface AuthStatus {
  setupRequired: boolean;
  user: User | null;
  transcode: boolean;
  /** A passkey exists for this address. */
  passkeys?: boolean;
  /** The Android app answers from its downloads (docs/android.md, "Offline"). */
  offline?: boolean;
}

/** An app password for the Subsonic API; the secret is only known at creation. */
export interface AppPassword {
  id: number;
  name: string;
  createdAt: string;
  lastUsedAt: string | null;
}

export interface Passkey {
  id: number;
  name: string;
  createdAt: string;
  lastUsedAt: string | null;
  /** The address (domain) it is valid for. */
  rpId: string;
  /** The whole address, with the port if it has one; it is valid only there. */
  origin: string;
  /** Valid for the address the app is open at. */
  here: boolean;
}

export interface LoginSecurity {
  twoFactor: { enabled: boolean; enabledAt: string | null; recoveryCodesLeft: number };
  passkeys: Passkey[];
  maxPasskeys: number;
}

/** A started WebAuthn exchange (lib/passkeys.ts runs the browser's part). */
export interface PasskeyCeremony {
  ceremony: string;
  options: { publicKey: any };
}

/** The Android app this server has to offer. */
export interface AndroidRelease {
  versionCode: number;
  versionName: string;
  /** Bytes. */
  size: number;
  sha256: string;
}

export const ANDROID_APK_URL = "/api/app/android/apk";

const CODE_ERRORS = {
  two_factor_required: "two_factor_needed",
  two_factor_invalid: "two_factor_wrong",
  wrong_password: "wrong_password",
  passkey_invalid: "passkey_failed",
  passkeys_unavailable: "passkeys_unavailable",
  own_account: "own_account",
} as const;

/** Maps an account error from the server to a translated message key. */
export function accountError(
  e: unknown,
):
  | (typeof CODE_ERRORS)[keyof typeof CODE_ERRORS]
  | "login_failed"
  | "login_locked"
  | "setup_token_invalid"
  | "username_taken"
  | "invalid_username"
  | "weak_password"
  | "last_admin"
  | "error_generic" {
  if (!(e instanceof ApiError)) return "error_generic";
  if (e.code && Object.hasOwn(CODE_ERRORS, e.code)) return CODE_ERRORS[e.code as keyof typeof CODE_ERRORS];
  if (e.status === 401) return "login_failed";
  if (e.status === 429) return "login_locked";
  if (e.status === 403 && e.message.includes("setup token")) return "setup_token_invalid";
  if (e.message.includes("taken")) return "username_taken";
  if (e.message.includes("username must")) return "invalid_username";
  if (e.message.includes("password must")) return "weak_password";
  if (e.message.includes("last admin")) return "last_admin";
  return "error_generic";
}

export default {
  /** Null if the server has no app. */
  androidApp: () =>
    get<AndroidRelease>("/api/app/android").catch((e: unknown) => {
      if (e instanceof ApiError && e.status === 404) return null;
      throw e;
    }),
  setDiscoveryRange: (discoveryRange: number) => request<User>("PATCH", "/api/me", { discoveryRange }),
  setPlaylistBlend: (playlistBlend: number) => request<User>("PATCH", "/api/me", { playlistBlend }),
  setDiscoveryFetch: (discoveryFetch: boolean) => request<User>("PATCH", "/api/me", { discoveryFetch }),
  authStatus: () => get<AuthStatus>("/api/auth/status"),
  setup: (username: string, password: string, displayName: string, setupToken: string) =>
    request<User>("POST", "/api/auth/setup", { username, password, displayName, setupToken }),
  login: (username: string, password: string, code?: string) => request<User>("POST", "/api/auth/login", { username, password, code }),
  passkeyLoginBegin: () => request<PasskeyCeremony>("POST", "/api/auth/passkey/begin", {}),
  passkeyLoginFinish: (ceremony: string, credential: unknown) => request<User>("POST", "/api/auth/passkey/finish", { ceremony, credential }),
  loginSecurity: () => get<LoginSecurity>("/api/me/login-security"),
  twoFactorSetup: (password: string) => request<{ secret: string; uri: string }>("POST", "/api/me/two-factor/setup", { password }),
  twoFactorEnable: (code: string) => request<{ recoveryCodes: string[] }>("POST", "/api/me/two-factor/enable", { code }),
  twoFactorDisable: (password: string, code: string) => request<void>("POST", "/api/me/two-factor/disable", { password, code }),
  newRecoveryCodes: (password: string, code: string) =>
    request<{ recoveryCodes: string[] }>("POST", "/api/me/two-factor/recovery-codes", { password, code }),
  passkeyBegin: (password: string, code?: string) => request<PasskeyCeremony>("POST", "/api/me/passkeys/begin", { password, code }),
  passkeyFinish: (ceremony: string, name: string, credential: unknown) =>
    request<Passkey>("POST", "/api/me/passkeys/finish", { ceremony, name, credential }),
  renamePasskey: (id: number, name: string) => request<Passkey>("PATCH", `/api/me/passkeys/${id}`, { name }),
  deletePasskey: (id: number) => request<void>("DELETE", `/api/me/passkeys/${id}`),
  resetLoginSecurity: (id: number) => request<void>("POST", `/api/users/${id}/reset-login-security`),
  logout: () => request<void>("POST", "/api/auth/logout"),
  updateMe: (displayName: string) => request<User>("PATCH", "/api/me", { displayName }),
  setAvatar: (image: Blob) => request<User>("PUT", "/api/me/avatar", image),
  deleteAvatar: () => request<User>("DELETE", "/api/me/avatar"),
  changePassword: (current: string, next: string) =>
    request<void>("POST", "/api/me/password", { current, new: next }),
  appPasswords: () => get<{ items: AppPassword[]; max: number }>("/api/me/app-passwords"),
  createAppPassword: (name: string) => request<AppPassword & { secret: string }>("POST", "/api/me/app-passwords", { name }),
  revokeAppPassword: (id: number) => request<void>("DELETE", `/api/me/app-passwords/${id}`),
  users: () => get<{ items: User[] }>("/api/users").then((r) => r.items),
  createUser: (u: { username: string; password: string; displayName: string; role: Role }) =>
    request<User>("POST", "/api/users", u),
  updateUser: (id: number, upd: { displayName?: string; role?: Role; password?: string }) =>
    request<User>("PATCH", `/api/users/${id}`, upd),
  deleteUser: (id: number) => request<void>("DELETE", `/api/users/${id}`),
};
