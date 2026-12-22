import { test } from "node:test";
import assert from "node:assert/strict";
import { describeDevice } from "./deviceName.ts";

const WIN = "Windows NT 10.0; Win64; x64";
const MAC = "Macintosh; Intel Mac OS X 10_15_7";
const LINUX = "X11; Linux x86_64";
const ANDROID = "Linux; Android 14; K";
const IPHONE = "iPhone; CPU iPhone OS 18_0 like Mac OS X";
const IPAD = "iPad; CPU OS 18_0 like Mac OS X";

const chromium = (system: string, tail = "") => `Mozilla/5.0 (${system}) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 ${tail}`;
const chrome = (system: string, mobile = false) => chromium(system, `${mobile ? "Mobile " : ""}Safari/537.36`);
const firefox = (system: string) => `Mozilla/5.0 (${system}; rv:132.0) Gecko/20100101 Firefox/132.0`;
const safari = (system: string, extra = "Version/18.0") => `Mozilla/5.0 (${system}) AppleWebKit/605.1.15 (KHTML, like Gecko) ${extra} Safari/604.1`;

const cases: [string, number, string, string][] = [
  [chrome(WIN), 0, "Chrome · Windows", "desktop"],
  [chrome(MAC), 0, "Chrome · macOS", "desktop"],
  [chrome(LINUX), 0, "Chrome · Linux", "desktop"],
  [chrome(ANDROID, true), 5, "Chrome · Android", "phone"],
  [chrome(ANDROID), 5, "Chrome · Android", "tablet"],
  [safari(IPHONE, "CriOS/130.0 Mobile/15E148"), 5, "Chrome · iPhone", "phone"],
  [`${chrome(WIN)} Edg/130.0.0.0`, 0, "Edge · Windows", "desktop"],
  [`${chrome(MAC)} Edg/130.0.0.0`, 0, "Edge · macOS", "desktop"],
  [`${chrome(ANDROID, true)} EdgA/130.0.0.0`, 5, "Edge · Android", "phone"],
  [safari(IPHONE, "EdgiOS/130.0 Version/18.0 Mobile/15E148"), 5, "Edge · iPhone", "phone"],
  [firefox(WIN), 0, "Firefox · Windows", "desktop"],
  [firefox("Macintosh; Intel Mac OS X 10.15"), 0, "Firefox · macOS", "desktop"],
  [firefox(LINUX), 0, "Firefox · Linux", "desktop"],
  ["Mozilla/5.0 (Android 14; Mobile; rv:132.0) Gecko/132.0 Firefox/132.0", 5, "Firefox · Android", "phone"],
  [safari(IPHONE, "FxiOS/132.0 Mobile/15E148"), 5, "Firefox · iPhone", "phone"],
  [safari(MAC), 0, "Safari · macOS", "desktop"],
  [safari(IPHONE), 5, "Safari · iPhone", "phone"],
  [safari(IPAD), 5, "Safari · iPad", "tablet"],
  [safari(MAC), 5, "Safari · iPad", "tablet"],
  [chromium(ANDROID, "Mobile Safari/537.36").replace("Chrome/", "SamsungBrowser/27.0 Chrome/"), 5, "Samsung Internet · Android", "phone"],
  [chromium(LINUX, "Safari/537.36").replace("Chrome/", "SamsungBrowser/27.0 Chrome/"), 0, "Samsung Internet · Linux", "desktop"],
  ["curl/8.0", 0, "Browser", "desktop"],
];

test("names and kinds from user agents", () => {
  for (const [ua, touch, name, kind] of cases) assert.deepEqual(describeDevice(ua, touch), { name, kind }, ua);
});
