export const MIN_IMAGE_SCALE = 1;
export const MAX_IMAGE_SCALE = 8;
export const IMAGE_ZOOM_STEPS = [1, 1.5, 2, 3, 4, 6, 8];

export function clampScale(scale: number): number {
	return Math.min(Math.max(scale, MIN_IMAGE_SCALE), MAX_IMAGE_SCALE);
}

export function stepScale(scale: number, direction: -1 | 1): number {
	if (direction > 0) {
		return IMAGE_ZOOM_STEPS.find((step) => step > scale + 0.01) ?? MAX_IMAGE_SCALE;
	}
	return [...IMAGE_ZOOM_STEPS].reverse().find((step) => step < scale - 0.01) ?? MIN_IMAGE_SCALE;
}

export function clampOffset(
	offset: { x: number; y: number },
	scale: number,
	size: { width: number; height: number },
): { x: number; y: number } {
	if (scale <= MIN_IMAGE_SCALE) return { x: 0, y: 0 };
	const maxX = (size.width * (scale - 1)) / 2;
	const maxY = (size.height * (scale - 1)) / 2;
	return {
		x: Math.min(Math.max(offset.x, -maxX), maxX),
		y: Math.min(Math.max(offset.y, -maxY), maxY),
	};
}
