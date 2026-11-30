// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("../../context", () => ({
	useControlApi: () => ({
		client: {
			me: vi.fn().mockResolvedValue({
				kind: "user",
				role: "admin",
				user: { id: "u1", email: "admin@example.com" },
			}),
			logout: vi.fn().mockResolvedValue(null),
		},
	}),
}));
vi.mock("@lework/store", () => ({
	readServerBaseURL: () => "https://cp.example.com/v1",
	saveServerBaseURL: vi.fn(),
	testServerConnection: vi.fn(),
}));

import { ControlSettingsView } from "./control-settings-view";

afterEach(cleanup);

describe("ControlSettingsView", () => {
	it("shows the account, address and desktop edit action", async () => {
		render(<ControlSettingsView editableAddress />);
		expect(await screen.findByText("admin@example.com")).toBeTruthy();
		expect(screen.getByText("https://cp.example.com/v1")).toBeTruthy();
		expect(screen.getByText("修改服务地址")).toBeTruthy();
	});
});
