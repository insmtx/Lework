// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { PageHeader } from "./page-header";

afterEach(cleanup);

describe("PageHeader", () => {
	it("返回按钮默认读作「返回」", () => {
		render(<PageHeader title="标题" onBack={vi.fn()} />);

		expect(screen.getByLabelText("返回")).toBeTruthy();
	});

	it("backLabel 提供具体返回目的", () => {
		const onBack = vi.fn();
		render(<PageHeader title="标题" onBack={onBack} backLabel="返回工作区列表" />);

		fireEvent.click(screen.getByLabelText("返回工作区列表"));
		expect(onBack).toHaveBeenCalledOnce();
	});
});
