import { test } from "node:test";
import assert from "node:assert/strict";
import "../testing/hooks.ts";

const { accountError } = await import("./account.ts");
const { ApiError } = await import("./http.ts");

test("accountError maps the codes of two-factor sign-in and passkeys", () => {
  const cases: [number, string | undefined, string][] = [
    [401, undefined, "login_failed"],
    [401, "two_factor_required", "two_factor_needed"],
    [401, "two_factor_invalid", "two_factor_wrong"],
    [401, "passkey_invalid", "passkey_failed"],
    [400, "passkeys_unavailable", "passkeys_unavailable"],
    [403, "wrong_password", "wrong_password"],
    [403, "two_factor_invalid", "two_factor_wrong"],
    [403, "two_factor_required", "two_factor_needed"],
    [409, "own_account", "own_account"],
    [429, undefined, "login_locked"],
    [500, undefined, "error_generic"],
  ];
  for (const [status, code, key] of cases) assert.equal(accountError(new ApiError(status, "x", code)), key, `${status} ${code}`);
  assert.equal(accountError(new TypeError("offline")), "error_generic");
});
