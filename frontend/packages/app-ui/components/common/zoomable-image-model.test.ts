import { describe, expect, it } from "vitest";

import { clampOffset, clampScale, stepScale } from "./zoomable-image-model";

describe("clampScale", () => {
	it("keeps scale inside 100%-800%", () => {
		expect(clampScale(0)).toBe(1);
		expect(clampScale(9)).toBe(8);
		expect(clampScale(2.5)).toBe(2.5);
	});
});

describe("stepScale", () => {
	it("walks the zoom steps and stops at the limits", () => {
		expect(stepScale(1, 1)).toBe(1.5);
		expect(stepScale(6, 1)).toBe(8);
		expect(stepScale(8, 1)).toBe(8);
		expect(stepScale(1, -1)).toBe(1);
		expect(stepScale(1.5, -1)).toBe(1);
	});
});

describe("clampOffset", () => {
	it("resets the offset at 100%", () => {
		expect(clampOffset({ x: 40, y: -40 }, 1, { width: 400, height: 200 })).toEqual({
			x: 0,
			y: 0,
		});
	});

	it("limits panning to the overflow of the zoomed content", () => {
		expect(clampOffset({ x: 999, y: -999 }, 2, { width: 400, height: 200 })).toEqual({
			x: 200,
			y: -100,
		});
	});
});
