/**
 * The pipeline drawing's view: a translation (x, y) and a scale k, applied to the whole drawing.
 * Only the canvas moves; boxes keep their places and nothing is stored.
 */
export interface View {
  x: number;
  y: number;
  k: number;
}

export const MIN_SCALE = 0.2;
export const MAX_SCALE = 2.5;
/** How far one + or − button press zooms. */
export const STEP = 1.25;

const clamp = (k: number) => Math.min(MAX_SCALE, Math.max(MIN_SCALE, k));

/** The view zoomed by factor around the point (px, py) of the viewport: that point stays put. */
export function zoomAt(v: View, factor: number, px: number, py: number): View {
  const k = clamp(v.k * factor);
  const f = k / v.k;
  return { k, x: px - (px - v.x) * f, y: py - (py - v.y) * f };
}

/** A wheel or trackpad delta as a zoom factor: up zooms in. */
export function wheelFactor(deltaY: number): number {
  return Math.exp(-deltaY * 0.0015);
}

/**
 * The view that shows a w×h drawing whole in a vw×vh viewport, never above its natural size:
 * centred across, at the top. A viewport with no size (not laid out yet) gets the natural size.
 */
export function fit(w: number, h: number, vw: number, vh: number): View {
  if (vw <= 0 || vh <= 0 || w <= 0 || h <= 0) return { x: 0, y: 0, k: 1 };
  const k = clamp(Math.min(1, vw / w, vh / h));
  return { k, x: Math.max(0, (vw - w * k) / 2), y: 0 };
}

/** The smallest scale a pipeline opens at: its text stays readable. */
export const FLOOR = 0.9;

/**
 * The view a drawing opens at: the fit, when that keeps it at `floor` or larger; otherwise
 * `floor`, anchored at the top left (where the providers are), to read left to right and pan.
 */
export function firstView(
  w: number,
  h: number,
  vw: number,
  vh: number,
  floor = FLOOR,
): View {
  const v = fit(w, h, vw, vh);
  return v.k >= floor ? v : { x: 0, y: 0, k: floor };
}

/**
 * The view moved left, as little as needed, so the box from x to x + w (drawing units) ends
 * `margin` px inside a vw-wide viewport; a box already in view leaves it as it is.
 */
export function reveal(
  v: View,
  x: number,
  w: number,
  vw: number,
  margin = 48,
): View {
  const right = v.x + (x + w) * v.k;
  if (vw <= 0 || right <= vw - margin) return v;
  return { ...v, x: Math.min(v.x, vw - margin - (x + w) * v.k) };
}
