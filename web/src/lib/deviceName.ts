// The automatic name and kind of this browser as a playback device, from its
// user agent. Pure, so it can be tested.

export type DeviceKind = "phone" | "tablet" | "desktop";

// The first match wins: most browsers also name the ones they are built on.
const BROWSERS: [RegExp, string][] = [
  [/FjolkaApp\//, "Fjolka App"],
  [/Edg(e|A|iOS)?\//, "Edge"],
  [/SamsungBrowser\//, "Samsung Internet"],
  [/OPR\/|OPiOS\//, "Opera"],
  [/Firefox\/|FxiOS\//, "Firefox"],
  [/Chrome\/|CriOS\//, "Chrome"],
  [/Safari\//, "Safari"],
];

/** `maxTouchPoints` tells an iPad from a Mac: iPadOS calls itself one. */
export function describeDevice(userAgent: string, maxTouchPoints = 0): { name: string; kind: DeviceKind } {
  const browser = BROWSERS.find(([re]) => re.test(userAgent))?.[1] ?? "Browser";
  let system = "";
  let kind: DeviceKind = "desktop";
  if (/iPhone|iPod/.test(userAgent)) [system, kind] = ["iPhone", "phone"];
  else if (/iPad/.test(userAgent) || (/Macintosh/.test(userAgent) && maxTouchPoints > 1)) [system, kind] = ["iPad", "tablet"];
  else if (/Android/.test(userAgent)) [system, kind] = ["Android", /Mobile/.test(userAgent) ? "phone" : "tablet"];
  else if (/Windows/.test(userAgent)) system = "Windows";
  else if (/Macintosh|Mac OS X/.test(userAgent)) system = "macOS";
  else if (/CrOS/.test(userAgent)) system = "ChromeOS";
  else if (/Linux/.test(userAgent)) system = "Linux";
  return { name: system ? `${browser} · ${system}` : browser, kind };
}
