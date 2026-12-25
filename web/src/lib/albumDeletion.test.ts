import { test } from "node:test";
import assert from "node:assert/strict";
import "./testing/hooks.ts";

const { ApiError } = await import("./api/index.ts");
const { deleteProblem, restoreProblem } = await import("./albumDeletion.ts");
const { m } = await import("./paraglide/messages.js");

const refused = (status: number, code?: string) => new ApiError(status, "failed", code);

test("why an album couldn't be deleted", () => {
  assert.equal(deleteProblem(refused(404)), m.album_delete_gone());
  assert.equal(deleteProblem(refused(409, "busy")), m.cl_err_busy());
  assert.equal(deleteProblem(refused(409, "scan_running")), m.cl_err_scan_running());
  assert.equal(deleteProblem(refused(409, "library_not_found")), m.cl_err_library());
  assert.equal(deleteProblem(refused(409, "library_not_writable")), m.cl_err_library());
  assert.equal(deleteProblem(refused(409, "file_problem")), m.album_delete_file_problem());
  assert.equal(deleteProblem(refused(500)), m.cl_err_generic());
  assert.equal(deleteProblem(new TypeError("network")), m.cl_err_generic());
});

test("why an album couldn't be restored, and whether the list is out of date", () => {
  assert.deepEqual(restoreProblem(refused(409, "already_there")), { text: m.album_restore_already_there(), gone: true });
  assert.deepEqual(restoreProblem(refused(409, "nothing_to_do")), { text: m.cl_singles_restore_gone(), gone: true });
  assert.deepEqual(restoreProblem(refused(409, "busy")), { text: m.cl_err_busy(), gone: false });
});
