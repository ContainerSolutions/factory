import { describe, expect, it } from 'vitest';
import {
  firstView,
  fit,
  FLOOR,
  MAX_SCALE,
  MIN_SCALE,
  wheelFactor,
  zoomAt,
  reveal,
} from './panzoom';

describe('panzoom', () => {
  it('zooms around the pointer: the point under it stays put', () => {
    const v = zoomAt({ x: 10, y: 20, k: 1 }, 2, 110, 70);
    expect(v.k).toBe(2);
    // The drawing point under (110, 70) was (100, 50); it still is.
    expect((110 - v.x) / v.k).toBe(100);
    expect((70 - v.y) / v.k).toBe(50);
  });

  it('keeps the scale within bounds', () => {
    expect(zoomAt({ x: 0, y: 0, k: 1 }, 100, 0, 0).k).toBe(MAX_SCALE);
    expect(zoomAt({ x: 0, y: 0, k: 1 }, 0.001, 0, 0).k).toBe(MIN_SCALE);
    expect(wheelFactor(-100)).toBeGreaterThan(1);
    expect(wheelFactor(100)).toBeLessThan(1);
  });

  it('fits a wide drawing, centres a small one, and leaves an unsized viewport alone', () => {
    expect(fit(2000, 500, 1000, 600)).toEqual({ k: 0.5, x: 0, y: 0 });
    expect(fit(400, 300, 1000, 600)).toEqual({ k: 1, x: 300, y: 0 });
    expect(fit(400, 300, 0, 0)).toEqual({ k: 1, x: 0, y: 0 });
  });

  it('opens at the fit, or at the floor from the left when the fit is smaller', () => {
    expect(firstView(400, 300, 1000, 600)).toEqual(fit(400, 300, 1000, 600));
    expect(firstView(1050, 300, 1000, 600)).toEqual({
      k: 1000 / 1050,
      x: 0,
      y: 0,
    });
    expect(firstView(3000, 500, 1000, 600)).toEqual({ k: FLOOR, x: 0, y: 0 });
    expect(firstView(800, 1200, 1000, 600)).toEqual({ k: FLOOR, x: 0, y: 0 });
  });
});

describe('reveal', () => {
  it.each([
    ['a box in view stays', { x: 0, y: 0, k: 1 }, 100, 1000, 0],
    [
      'a box past the right edge comes in',
      { x: 0, y: 0, k: 1 },
      1100,
      1000,
      -248,
    ],
    ['scaled', { x: 0, y: 0, k: 0.5 }, 2000, 1000, -98],
    ['no viewport yet', { x: 0, y: 0, k: 1 }, 5000, 0, 0],
  ])('%s', (_, v, x, vw, want) => {
    expect(reveal(v, x, 100, vw).x).toBe(want);
  });
});
