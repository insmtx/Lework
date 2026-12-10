"use client";

import { cn } from "@lework/ui/lib/utils";
import { ZoomIn, ZoomOut } from "lucide-react";
import {
	type PointerEvent as ReactPointerEvent,
	useCallback,
	useEffect,
	useRef,
	useState,
} from "react";

import {
	clampOffset,
	clampScale,
	MAX_IMAGE_SCALE,
	MIN_IMAGE_SCALE,
	stepScale,
} from "./zoomable-image-model";

type DragState = {
	pointerId: number;
	startX: number;
	startY: number;
	originX: number;
	originY: number;
};

export function ZoomableImage({
	src,
	alt,
	className,
}: {
	src: string;
	alt: string;
	className?: string;
}) {
	const [scale, setScale] = useState(MIN_IMAGE_SCALE);
	const [offset, setOffset] = useState({ x: 0, y: 0 });
	const containerRef = useRef<HTMLDivElement>(null);
	const imageRef = useRef<HTMLImageElement>(null);
	const dragRef = useRef<DragState | null>(null);

	// 换图时必须回到 100%，否则上一张的缩放和偏移会带到下一张。
	useEffect(() => {
		setScale(MIN_IMAGE_SCALE);
		setOffset({ x: 0, y: 0 });
	}, [src]);

	const containerSize = useCallback(
		() => ({
			width: containerRef.current?.clientWidth ?? 0,
			height: containerRef.current?.clientHeight ?? 0,
		}),
		[],
	);

	const imageSize = useCallback(
		() => ({
			width: imageRef.current?.clientWidth ?? 0,
			height: imageRef.current?.clientHeight ?? 0,
		}),
		[],
	);

	const applyScale = useCallback(
		(next: number) => {
			const value = clampScale(next);
			setScale(value);
			setOffset((current) => clampOffset(current, value, containerSize(), imageSize()));
		},
		[containerSize, imageSize],
	);

	const reset = useCallback(() => {
		setScale(MIN_IMAGE_SCALE);
		setOffset({ x: 0, y: 0 });
	}, []);

	const zoomByStep = useCallback(
		(direction: -1 | 1) => applyScale(stepScale(scale, direction)),
		[applyScale, scale],
	);

	const handleDoubleClick = () => {
		setScale((current) => (current === MIN_IMAGE_SCALE ? 2 : MIN_IMAGE_SCALE));
		setOffset({ x: 0, y: 0 });
	};

	const handlePointerDown = (event: ReactPointerEvent<HTMLImageElement>) => {
		if (scale <= MIN_IMAGE_SCALE) return;
		event.currentTarget.setPointerCapture(event.pointerId);
		dragRef.current = {
			pointerId: event.pointerId,
			startX: event.clientX,
			startY: event.clientY,
			originX: offset.x,
			originY: offset.y,
		};
	};

	const handlePointerMove = (event: ReactPointerEvent<HTMLImageElement>) => {
		const drag = dragRef.current;
		if (!drag || drag.pointerId !== event.pointerId) return;
		setOffset(
			clampOffset(
				{
					x: drag.originX + event.clientX - drag.startX,
					y: drag.originY + event.clientY - drag.startY,
				},
				scale,
				containerSize(),
				imageSize(),
			),
		);
	};

	const handlePointerEnd = (event: ReactPointerEvent<HTMLImageElement>) => {
		if (dragRef.current?.pointerId === event.pointerId) {
			dragRef.current = null;
		}
	};

	const handleKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
		if (scale <= MIN_IMAGE_SCALE) return;
		const { width, height } = containerSize();
		const delta =
			event.key === "ArrowLeft"
				? { x: -width / 4, y: 0 }
				: event.key === "ArrowRight"
					? { x: width / 4, y: 0 }
					: event.key === "ArrowUp"
						? { x: 0, y: -height / 4 }
						: event.key === "ArrowDown"
							? { x: 0, y: height / 4 }
							: null;
		if (!delta) return;
		event.preventDefault();
		setOffset((current) =>
			clampOffset(
				{ x: current.x + delta.x, y: current.y + delta.y },
				scale,
				containerSize(),
				imageSize(),
			),
		);
	};

	useEffect(() => {
		const container = containerRef.current;
		if (!container) return;
		// Ctrl/Cmd+滚轮才缩放，普通滚轮留给页面和抽屉滚动。
		const onWheel = (event: WheelEvent) => {
			if (!event.ctrlKey && !event.metaKey) return;
			event.preventDefault();
			zoomByStep(event.deltaY < 0 ? 1 : -1);
		};
		container.addEventListener("wheel", onWheel, { passive: false });
		return () => container.removeEventListener("wheel", onWheel);
	}, [zoomByStep]);

	const zoomed = scale > MIN_IMAGE_SCALE;
	const zoomPercent = `${Math.round(scale * 100)}%`;

	return (
		<div
			ref={containerRef}
			data-slot="zoomable-image"
			className={cn(
				"relative flex min-h-0 flex-1 items-center justify-center overflow-hidden",
				className,
			)}
		>
			<img
				ref={imageRef}
				src={src}
				alt={alt}
				draggable={false}
				onDoubleClick={handleDoubleClick}
				onPointerDown={handlePointerDown}
				onPointerMove={handlePointerMove}
				onPointerUp={handlePointerEnd}
				onPointerCancel={handlePointerEnd}
				className={cn(
					"max-h-full max-w-full select-none object-contain",
					zoomed ? "cursor-grab active:cursor-grabbing" : "cursor-default",
				)}
				style={{
					transform: `translate(${offset.x}px, ${offset.y}px) scale(${scale})`,
					transformOrigin: "center",
					touchAction: zoomed ? "none" : undefined,
				}}
			/>
			<div className="absolute inset-x-0 bottom-3 flex justify-center">
				<div
					role="toolbar"
					aria-label="图片缩放"
					onKeyDown={handleKeyDown}
					className="flex items-center gap-1 rounded-full border border-[var(--lework-control-border)] bg-[var(--lework-surface)]/90 px-1.5 py-1 shadow-md"
				>
					<button
						type="button"
						aria-label="缩小"
						title="缩小"
						onClick={() => zoomByStep(-1)}
						disabled={!zoomed}
						className="rounded-full p-1.5 text-[var(--lework-text-muted)] transition-colors hover:bg-[var(--lework-surface-soft)] disabled:opacity-40"
					>
						<ZoomOut className="size-4" />
					</button>
					<button
						type="button"
						aria-label={`重置缩放（当前 ${zoomPercent}）`}
						title="恢复到 100%"
						onClick={reset}
						className="w-11 rounded-full py-1 text-center text-xs tabular-nums text-[var(--lework-text-muted)] transition-colors hover:bg-[var(--lework-surface-soft)]"
					>
						{zoomPercent}
					</button>
					<button
						type="button"
						aria-label="放大"
						title="放大"
						onClick={() => zoomByStep(1)}
						disabled={scale >= MAX_IMAGE_SCALE}
						className="rounded-full p-1.5 text-[var(--lework-text-muted)] transition-colors hover:bg-[var(--lework-surface-soft)] disabled:opacity-40"
					>
						<ZoomIn className="size-4" />
					</button>
				</div>
			</div>
		</div>
	);
}
