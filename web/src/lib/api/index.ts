// Typed client for the Fjolka JSON API.
//
// One file per area holds its types and, as the default export, its methods; they are
// merged into `api` here. A new method goes into the file of its area; a new area file
// needs an import, an `export *` line and a place in `merge` below.

import account from "./account";
import cast from "./cast";
import cleanup from "./cleanup";
import covers from "./covers";
import devices from "./devices";
import discovery from "./discovery";
import downloads from "./downloads";
import leftovers from "./leftovers";
import library from "./library";
import metadata from "./metadata";
import musicAssistant from "./musicAssistant";
import playlistImport from "./playlistImport";
import playlists from "./playlists";
import requests from "./requests";
import spotify from "./spotify";

export * from "./account";
export * from "./cast";
export * from "./cleanup";
export * from "./covers";
export * from "./devices";
export * from "./discovery";
export * from "./downloads";
export * from "./leftovers";
export * from "./library";
export * from "./metadata";
export * from "./musicAssistant";
export * from "./playlistImport";
export * from "./playlists";
export * from "./requests";
export * from "./spotify";
export { ApiError, setUnauthorizedHandler } from "./http";
export type { Page, PagedList } from "./http";

// A method name used by two areas would silently replace the other one. The check is on
// the types: with a duplicate, `api` has none of the methods and the error names it.
type Duplicates<Areas extends object[], Seen = never> = Areas extends [infer Head, ...infer Rest extends object[]]
  ? (keyof Head & Seen) | Duplicates<Rest, Seen | keyof Head>
  : never;
type Intersection<Areas extends object[]> = Areas extends [infer Head, ...infer Rest extends object[]] ? Head & Intersection<Rest> : unknown;
type Merged<Areas extends object[]> = [Duplicates<Areas>] extends [never] ? Intersection<Areas> : { duplicateApiMethod: Duplicates<Areas> };

const merge = <Areas extends object[]>(...areas: Areas) => Object.assign({}, ...areas) as Merged<Areas>;

export const api = merge(account, cast, cleanup, covers, devices, discovery, downloads, leftovers, library, metadata, musicAssistant, playlistImport, playlists, requests, spotify);
