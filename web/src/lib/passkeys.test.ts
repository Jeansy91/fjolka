import { test } from "node:test";
import assert from "node:assert/strict";
import {
  credentialToJSON,
  fromBase64url,
  parseCreationOptions,
  parseRequestOptions,
  passkeyCancelled,
  passkeyExists,
  passkeySupport,
  toBase64url,
  type PasskeyEnv,
} from "./passkeys.ts";

const env = (over: Partial<PasskeyEnv> = {}): PasskeyEnv => ({ nativeApp: false, secure: true, hostname: "music.example.org", publicKeys: true, ...over });
const bytes = (...b: number[]) => new Uint8Array(b).buffer;
const list = (b: ArrayBuffer) => [...new Uint8Array(b)];

test("passkeySupport names the first thing in the way", () => {
  assert.equal(passkeySupport(env()), "ok");
  assert.equal(passkeySupport(env({ hostname: "localhost" })), "ok");
  assert.equal(passkeySupport(env({ nativeApp: true, secure: false })), "android_app");
  assert.equal(passkeySupport(env({ secure: false, publicKeys: false })), "insecure");
  assert.equal(passkeySupport(env({ secure: false, hostname: "192.168.1.5" })), "insecure");
  assert.equal(passkeySupport(env({ hostname: "192.168.1.5" })), "ip_address");
  assert.equal(passkeySupport(env({ hostname: "[fd00::1]" })), "ip_address");
  assert.equal(passkeySupport(env({ publicKeys: false })), "unsupported");
  assert.equal(passkeySupport(env({ hostname: "10.example.org" })), "ok");
});

test("base64url without padding, both ways", () => {
  assert.equal(toBase64url(bytes(251, 255, 254, 1)), "-__-AQ");
  assert.deepEqual(list(fromBase64url("-__-AQ")), [251, 255, 254, 1]);
  assert.equal(toBase64url(bytes()), "");
});

test("options are decoded by hand without the browser's parsers", () => {
  const created = parseCreationOptions({ challenge: "AQID", rp: { id: "x" }, user: { id: "BAU", name: "a" }, excludeCredentials: [{ type: "public-key", id: "Bg" }] });
  assert.deepEqual(list(created.challenge), [1, 2, 3]);
  assert.deepEqual(list(created.user.id), [4, 5]);
  assert.deepEqual(list(created.excludeCredentials[0].id), [6]);
  assert.equal(created.rp.id, "x");
  const requested = parseRequestOptions({ challenge: "AQID", rpId: "x" });
  assert.deepEqual(list(requested.challenge), [1, 2, 3]);
  assert.equal("allowCredentials" in requested, false);
});

const credential = (response: object, extra: object = {}) => ({ id: "AQ", rawId: bytes(1), type: "public-key", response, ...extra });

test("a credential's own toJSON is used when it works", () => {
  assert.deepEqual(credentialToJSON(credential({}, { toJSON: () => ({ own: true }) })), { own: true });
});

test("a new credential is encoded by hand when toJSON throws", () => {
  const broken = credential(
    { clientDataJSON: bytes(2), attestationObject: bytes(3), getTransports: () => ["internal"] },
    {
      toJSON: () => {
        throw new TypeError("Illegal invocation");
      },
    },
  );
  assert.deepEqual(credentialToJSON(broken), {
    id: "AQ",
    rawId: "AQ",
    type: "public-key",
    clientExtensionResults: {},
    response: { clientDataJSON: "Ag", attestationObject: "Aw", transports: ["internal"] },
  });
});

test("a sign-in answer is encoded by hand without toJSON", () => {
  const json = credentialToJSON(credential({ clientDataJSON: bytes(2), authenticatorData: bytes(3), signature: bytes(4), userHandle: bytes(5) })) as { response: object };
  assert.deepEqual(json.response, { clientDataJSON: "Ag", authenticatorData: "Aw", signature: "BA", userHandle: "BQ" });
});

test("cancelled and already registered are told apart", () => {
  assert.equal(passkeyCancelled({ name: "NotAllowedError" }), true);
  assert.equal(passkeyCancelled({ name: "AbortError" }), true);
  assert.equal(passkeyCancelled(new Error("x")), false);
  assert.equal(passkeyExists({ name: "InvalidStateError" }), true);
  assert.equal(passkeyExists(null), false);
});
