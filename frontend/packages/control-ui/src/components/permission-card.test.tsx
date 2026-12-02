// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { PermissionRequest } from "../types";
import { PermissionCard } from "./permission-card";

const permission: PermissionRequest = {
	id: "perm_1",
	sessionID: "s1",
	action: "bash",
	resources: ["rm -rf build"],
};

afterEach(cleanup);

describe("PermissionCard reject reason", () => {
	it("拒绝时可以先填理由再确认", async () => {
		const onResolve = vi.fn().mockResolvedValue(undefined);
		render(<PermissionCard permission={permission} onResolve={onResolve} />);

		fireEvent.click(screen.getByRole("button", { name: "拒绝" }));
		fireEvent.change(screen.getByLabelText("拒绝理由（可选）"), {
			target: { value: "不要动构建目录" },
		});
		fireEvent.click(screen.getByRole("button", { name: "确认拒绝" }));

		await waitFor(() =>
			expect(onResolve).toHaveBeenCalledWith(permission, "reject", "不要动构建目录"),
		);
	});

	it("不填理由时传 undefined", async () => {
		const onResolve = vi.fn().mockResolvedValue(undefined);
		render(<PermissionCard permission={permission} onResolve={onResolve} />);

		fireEvent.click(screen.getByRole("button", { name: "拒绝" }));
		fireEvent.click(screen.getByRole("button", { name: "确认拒绝" }));

		await waitFor(() => expect(onResolve).toHaveBeenCalledWith(permission, "reject", undefined));
	});

	it("取消后回到三个按钮", () => {
		const onResolve = vi.fn().mockResolvedValue(undefined);
		render(<PermissionCard permission={permission} onResolve={onResolve} />);

		fireEvent.click(screen.getByRole("button", { name: "拒绝" }));
		fireEvent.click(screen.getByRole("button", { name: "取消" }));

		expect(screen.getByRole("button", { name: "拒绝" })).toBeInTheDocument();
		expect(screen.queryByLabelText("拒绝理由（可选）")).toBeNull();
	});

	it("按 Esc 取消填写理由", () => {
		render(<PermissionCard permission={permission} onResolve={vi.fn()} />);

		fireEvent.click(screen.getByRole("button", { name: "拒绝" }));
		fireEvent.keyDown(screen.getByLabelText("拒绝理由（可选）"), { key: "Escape" });

		expect(screen.getByRole("button", { name: "拒绝" })).toBeInTheDocument();
		expect(screen.queryByLabelText("拒绝理由（可选）")).toBeNull();
	});

	it("允许一次不要求理由", async () => {
		const onResolve = vi.fn().mockResolvedValue(undefined);
		render(<PermissionCard permission={permission} onResolve={onResolve} />);

		fireEvent.click(screen.getByRole("button", { name: "允许一次" }));

		await waitFor(() => expect(onResolve).toHaveBeenCalledWith(permission, "once", undefined));
	});
});

describe("PermissionCard allowAlways", () => {
	it("allowAlways=false 时隐藏总是允许，保留允许一次与拒绝", () => {
		render(
			<PermissionCard
				permission={permission}
				allowAlways={false}
				onResolve={async () => undefined}
			/>,
		);
		expect(screen.getByRole("button", { name: "允许一次" })).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "拒绝" })).toBeInTheDocument();
		expect(screen.queryByText("总是允许")).toBeNull();
		expect(screen.getByText("「拒绝」也会拒绝本会话中其他待处理请求。")).toBeInTheDocument();
	});

	it("省略 allowAlways 时显示总是允许", () => {
		render(<PermissionCard permission={permission} onResolve={async () => undefined} />);
		expect(screen.getByText("总是允许")).toBeInTheDocument();
	});
});
