import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import { ZoomableImage } from "./ZoomableImage";

describe("ZoomableImage", () => {
	afterEach(cleanup);

	it("starts at 100% and disables zoom out", () => {
		render(<ZoomableImage src="blob:one" alt="示例图" />);

		const image = screen.getByRole("img", { name: "示例图" });
		expect(image).toBeInTheDocument();
		expect(image).toHaveClass("max-h-full", "max-w-full", "object-contain");
		expect(screen.getByRole("button", { name: /重置缩放/ })).toHaveTextContent("100%");
		expect(screen.getByRole("button", { name: "缩小" })).toBeDisabled();
	});

	it("zooms in and out with the toolbar", () => {
		render(<ZoomableImage src="blob:one" alt="示例图" />);

		fireEvent.click(screen.getByRole("button", { name: "放大" }));
		expect(screen.getByRole("button", { name: /重置缩放/ })).toHaveTextContent("150%");
		fireEvent.click(screen.getByRole("button", { name: "放大" }));
		expect(screen.getByRole("button", { name: /重置缩放/ })).toHaveTextContent("200%");
		fireEvent.click(screen.getByRole("button", { name: "缩小" }));
		expect(screen.getByRole("button", { name: /重置缩放/ })).toHaveTextContent("150%");
	});

	it("toggles 100% and 200% on double click", () => {
		render(<ZoomableImage src="blob:one" alt="示例图" />);
		const image = screen.getByRole("img", { name: "示例图" });

		fireEvent.doubleClick(image);
		expect(screen.getByRole("button", { name: /重置缩放/ })).toHaveTextContent("200%");
		fireEvent.doubleClick(image);
		expect(screen.getByRole("button", { name: /重置缩放/ })).toHaveTextContent("100%");
	});

	it("resets the zoom when the image changes", () => {
		const { rerender } = render(<ZoomableImage src="blob:one" alt="第一张" />);
		fireEvent.click(screen.getByRole("button", { name: "放大" }));
		expect(screen.getByRole("button", { name: /重置缩放/ })).toHaveTextContent("150%");

		rerender(<ZoomableImage src="blob:two" alt="第二张" />);
		expect(screen.getByRole("button", { name: /重置缩放/ })).toHaveTextContent("100%");
	});

	it("disables zoom in at 800%", () => {
		render(<ZoomableImage src="blob:one" alt="示例图" />);
		const zoomIn = screen.getByRole("button", { name: "放大" });
		for (let i = 0; i < 6; i += 1) fireEvent.click(zoomIn);

		expect(screen.getByRole("button", { name: /重置缩放/ })).toHaveTextContent("800%");
		expect(zoomIn).toBeDisabled();
	});

	it("pans with arrow keys when zoomed", () => {
		render(<ZoomableImage src="blob:one" alt="示例图" />);
		const image = screen.getByRole("img", { name: "示例图" });
		const toolbar = screen.getByRole("toolbar", { name: "图片缩放" });
		const container = document.querySelector('[data-slot="zoomable-image"]') as HTMLElement;
		for (const element of [container, image]) {
			Object.defineProperty(element, "clientWidth", { value: 400 });
			Object.defineProperty(element, "clientHeight", { value: 300 });
		}

		fireEvent.click(screen.getByRole("button", { name: "放大" }));
		fireEvent.click(screen.getByRole("button", { name: "放大" }));
		fireEvent.keyDown(toolbar, { key: "ArrowRight" });

		expect(image.style.transform).toContain("translate(100px, 0px)");
	});
});
