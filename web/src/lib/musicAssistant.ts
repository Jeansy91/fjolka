// The parts of the Music Assistant setup that need no page.

/** What was typed as an address, with http:// if the scheme is missing. */
export function normalizeAddress(input: string): string {
  const s = input.trim();
  return !s || /^[a-z][a-z0-9+.-]*:\/\//i.test(s) ? s : `http://${s}`;
}

/** The step of the guide an error code of the server belongs to; an unknown one stays on the last. */
export function errorStep(code: string | undefined): 1 | 2 | 3 {
  switch (code) {
    case "invalid_url":
    case "unreachable":
    case "too_old":
      return 1;
    case "token_invalid":
    case "token_rights":
      return 2;
    default:
      return 3;
  }
}
