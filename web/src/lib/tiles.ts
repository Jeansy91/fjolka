// How many cover tiles of at least `min` px fit side by side.
export const fitColumns = (width: number, min = 170, gap = 16) => Math.floor((width + gap) / (min + gap));
