import { test } from "node:test";
import assert from "node:assert/strict";
import { errorStep, normalizeAddress } from "./musicAssistant.ts";

test("an address without a scheme gets http://", () => {
  assert.equal(normalizeAddress(" 192.168.1.20:8095 "), "http://192.168.1.20:8095");
  assert.equal(normalizeAddress("music.local:8095"), "http://music.local:8095");
  assert.equal(normalizeAddress("localhost"), "http://localhost");
});

test("an address with a scheme stays, only trimmed", () => {
  assert.equal(normalizeAddress(" https://ma.example.org/sub "), "https://ma.example.org/sub");
  assert.equal(normalizeAddress("HTTP://10.0.0.5:8095"), "HTTP://10.0.0.5:8095");
  assert.equal(normalizeAddress("   "), "");
});

test("each error code belongs to a step of the guide", () => {
  const steps = {
    1: ["invalid_url", "unreachable", "too_old"],
    2: ["token_invalid", "token_rights"],
    3: ["invalid_fjolka_url", "source_failed", "too_many_app_passwords", "something_else", undefined],
  };
  for (const [step, codes] of Object.entries(steps)) {
    for (const code of codes) assert.equal(errorStep(code), Number(step), String(code));
  }
});
