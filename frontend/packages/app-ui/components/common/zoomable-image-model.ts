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
	container: { width: number; height: number },
	image: { width: number; height: number },
): { x: number; y: number } {
	if (scale <= MIN_IMAGE_SCALE) return { x: 0, y: 0 };
	// 按图片实际显示尺寸算溢出：图片没填满容器的轴不允许平移，否则会被拖出视野。
	const maxX = Math.max(0, (image.width * scale - container.width) / 2);
	const maxY = Math.max(0, (image.height * scale - container.height) / 2);
	return {
		x: Math.min(Math.max(offset.x, -maxX), maxX),
		y: Math.min(Math.max(offset.y, -maxY), maxY),
	};
}
