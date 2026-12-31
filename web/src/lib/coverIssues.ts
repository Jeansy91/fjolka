// Texts of the cover check findings and cover sources, shared by the admin
// pages that show them. They read the UI language at call time.
import { m } from "./paraglide/messages.js";
import type { CoverFlag, CoverIssue, CoverIssueCode } from "./api/covers";
import { number } from "./format";
import { prefs } from "./prefs.svelte";

const n = (v: number) => number(v, prefs.locale);
const decimal = (v: number) => new Intl.NumberFormat(prefs.locale, { maximumFractionDigits: 1 }).format(v);

const sideText = (sides?: CoverIssue["sides"]) =>
  (sides ?? []).map((s) => ({ top: m.cc_side_top, right: m.cc_side_right, bottom: m.cc_side_bottom, left: m.cc_side_left })[s]()).join(", ");

export function issueText(i: CoverIssue): string {
  const v = i.value ?? 0;
  switch (i.code) {
    case "low_resolution":
      return m.cc_issue_low_resolution({ value: n(Math.round(v)) });
    case "upscaled":
      return m.cc_issue_upscaled({ value: n(Math.round(v)) });
    case "jpeg_quality":
      return m.cc_issue_jpeg_quality({ value: n(Math.round(v)) });
    case "blocky":
      return m.cc_issue_blocky();
    case "not_square":
      return m.cc_issue_not_square();
    case "border":
      return m.cc_issue_border({ sides: sideText(i.sides), value: decimal(v) });
    case "skewed":
      return m.cc_issue_skewed({ value: decimal(Math.abs(v)) });
    case "parental_advisory":
      return m.cc_issue_parental_advisory();
    default:
      return "";
  }
}

/**
 * The findings this app has a text for. Stored results can hold others, from an
 * older or newer server, until the cover is checked again.
 */
export const knownIssues = (issues: CoverIssue[]) => issues.filter((i) => issueText(i) !== "");

/** Plain label of an issue code, for filter chips (no values). */
export const codeText = (code: CoverIssueCode) =>
  issueText({ code, severity: "hint", value: undefined, sides: undefined }).split(" · ")[0];

/** Whether cutting a cover square can fix a finding (scan edges and borders too). */
export const squareHelps = (code: CoverIssueCode) => code === "not_square" || code === "border";

const sources = { local: () => m.cc_source_local(), embedded: () => m.cc_source_embedded(), online: () => m.cc_source_online(), upload: () => m.cc_source_upload(), retouch: () => m.cc_source_retouch() };

/** Where a cover comes from; "" when that isn't known. */
export const sourceText = (source: CoverFlag["source"] | "") => (source ? (sources[source]?.() ?? "") : "");
