// Passkeys in the browser: whether they can work here, and the WebAuthn data as it travels to and
// from the server (JSON with base64url). The newer browser functions do that themselves; older Safari
// has none, and some password manager extensions hand out credentials whose toJSON is missing or throws.

import { findNativeApp } from "./player/nativeBridge.ts";

export type PasskeySupport = "ok" | "android_app" | "insecure" | "ip_address" | "unsupported";

export interface PasskeyEnv {
  /** In the Android app: its WebView has no passkeys. */
  nativeApp: boolean;
  /** window.isSecureContext */
  secure: boolean;
  hostname: string;
  /** The browser has PublicKeyCredential. */
  publicKeys: boolean;
}

/** IPv4 or IPv6 (location.hostname writes the latter in brackets); neither can be the ID of a passkey. */
const isIpAddress = (hostname: string) => /^(\d{1,3}\.){3}\d{1,3}$/.test(hostname) || hostname.includes(":");

export function passkeySupport(env: PasskeyEnv): PasskeySupport {
  if (env.nativeApp) return "android_app";
  // Before "unsupported": an insecure page has no PublicKeyCredential at all.
  if (!env.secure) return "insecure";
  if (isIpAddress(env.hostname)) return "ip_address";
  return env.publicKeys ? "ok" : "unsupported";
}

export const currentPasskeySupport = () =>
  passkeySupport({
    nativeApp: !!findNativeApp(),
    secure: window.isSecureContext,
    hostname: location.hostname,
    publicKeys: "PublicKeyCredential" in window,
  });

export function toBase64url(data: ArrayBuffer | Uint8Array): string {
  const bytes = data instanceof Uint8Array ? data : new Uint8Array(data);
  let s = "";
  for (const b of bytes) s += String.fromCharCode(b);
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function fromBase64url(text: string): ArrayBuffer {
  const s = atob(text.replace(/-/g, "+").replace(/_/g, "/"));
  const bytes = new Uint8Array(s.length);
  for (let i = 0; i < s.length; i++) bytes[i] = s.charCodeAt(i);
  return bytes.buffer;
}

/** The server's options: `{publicKey: {...}}`. */
export interface ServerOptions {
  publicKey: any;
}

const descriptor = (c: any) => ({ ...c, id: fromBase64url(c.id) });

export function parseCreationOptions(json: any): any {
  const native = (globalThis as any).PublicKeyCredential?.parseCreationOptionsFromJSON;
  if (native) {
    try {
      return native.call((globalThis as any).PublicKeyCredential, json);
    } catch {
      /* by hand */
    }
  }
  return {
    ...json,
    challenge: fromBase64url(json.challenge),
    user: { ...json.user, id: fromBase64url(json.user.id) },
    ...(json.excludeCredentials ? { excludeCredentials: json.excludeCredentials.map(descriptor) } : {}),
  };
}

export function parseRequestOptions(json: any): any {
  const native = (globalThis as any).PublicKeyCredential?.parseRequestOptionsFromJSON;
  if (native) {
    try {
      return native.call((globalThis as any).PublicKeyCredential, json);
    } catch {
      /* by hand */
    }
  }
  return {
    ...json,
    challenge: fromBase64url(json.challenge),
    ...(json.allowCredentials ? { allowCredentials: json.allowCredentials.map(descriptor) } : {}),
  };
}

export function credentialToJSON(credential: any): unknown {
  if (typeof credential.toJSON === "function") {
    try {
      return credential.toJSON();
    } catch {
      /* by hand */
    }
  }
  const r = credential.response;
  const response: Record<string, unknown> = { clientDataJSON: toBase64url(r.clientDataJSON) };
  if (r.attestationObject) {
    response.attestationObject = toBase64url(r.attestationObject);
    response.transports = r.getTransports?.() ?? [];
  } else {
    response.authenticatorData = toBase64url(r.authenticatorData);
    response.signature = toBase64url(r.signature);
    if (r.userHandle) response.userHandle = toBase64url(r.userHandle);
  }
  return {
    id: credential.id,
    rawId: toBase64url(credential.rawId),
    type: credential.type,
    ...(credential.authenticatorAttachment ? { authenticatorAttachment: credential.authenticatorAttachment } : {}),
    clientExtensionResults: credential.getClientExtensionResults?.() ?? {},
    response,
  };
}

/** Runs the browser's dialog for a new passkey. */
export async function createPasskey(options: ServerOptions, signal?: AbortSignal): Promise<unknown> {
  const credential = await navigator.credentials.create({ publicKey: parseCreationOptions(options.publicKey), signal });
  return credentialToJSON(credential);
}

/** Runs the browser's dialog for signing in. */
export async function getPasskey(options: ServerOptions): Promise<unknown> {
  const credential = await navigator.credentials.get({ publicKey: parseRequestOptions(options.publicKey) });
  return credentialToJSON(credential);
}

const errorName = (e: unknown) => (e as { name?: unknown } | null)?.name;

/** The person closed the browser's dialog, or let it run out. */
export const passkeyCancelled = (e: unknown) => errorName(e) === "NotAllowedError" || errorName(e) === "AbortError";

/** The authenticator already holds a passkey for this account. */
export const passkeyExists = (e: unknown) => errorName(e) === "InvalidStateError";
