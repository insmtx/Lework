// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { ApiClient, UsageSessionDetail, UsageSummary } from "@lework/api";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ControlApiProvider } from "../../context";
import { UsageView } from "./usage-view";

// recharts 的 ResponsiveContainer 依赖 ResizeObserver，jsdom 没有实现。
if (typeof globalThis.ResizeObserver === "undefined") {
	(globalThis as { ResizeObserver?: typeof ResizeObserver }).ResizeObserver = class {
		// recharts 在测试里不需要真正观察尺寸，空实现足够。
		observe() {
			return undefined;
		}
		unobserve() {
			return undefined;
		}
		disconnect() {
			return undefined;
		}
	} as unknown as typeof ResizeObserver;
}

const summary: UsageSummary = {
	range: { from: "2026-12-06T00:00:00Z", to: "2026-12-14T00:00:00Z", tz: "UTC" },
	totals: {
		turns: 12,
		runtime_ms: 3_600_000,
		sessions: 2,
		input_tokens: 123_000,
		output_tokens: 23_000,
		reasoning_tokens: 0,
		cache_read_tokens: 46_000,
		cache_write_tokens: 0,
		costs: [{ currency: "USD", micros: 1_230_000 }],
	},
	buckets: [
		{ key: "2026-12-12", turns: 6, runtime_ms: 1_800_000, sessions: 1, costs: [] },
		{ key: "2026-12-13", turns: 6, runtime_ms: 1_800_000, sessions: 1, costs: [] },
	],
	known: { tokens: true, cost: true },
};

const session = {
	node_id: "n1",
	session_id: "s1",
	project_key: "p1",
	title: "修复构建",
	engine: "opencode",
	turn_count: 6,
	runtime_ms: 1_800_000,
	input_tokens: 100,
	output_tokens: 50,
	reasoning_tokens: 0,
	cache_read_tokens: 0,
	cache_write_tokens: 0,
	costs: [{ currency: "USD", micros: 500_000 }],
	tokens_known: true,
	cost_known: true,
	last_seen_at: "2026-12-13T10:00:00Z",
};

const detail: UsageSessionDetail = {
	session,
	totals: summary.totals,
	computed: {
		input_tokens: 10,
		output_tokens: 5,
		reasoning_tokens: 0,
		cache_read_tokens: 0,
		cache_write_tokens: 0,
		cost_micros: 500_000,
	},
	synced_at: "2026-12-13T10:00:00Z",
	last_seen_at: "2026-12-13T10:00:00Z",
};

function fakeClient(overrides: Partial<ApiClient> = {}) {
	return {
		getUsageSummary: vi.fn().mockResolvedValue(summary),
		listUsageSessions: vi.fn().mockResolvedValue({ sessions: [session], total: 1 }),
		getUsageStatus: vi.fn().mockResolvedValue({
			nodes: [
				{
					node_id: "n1",
					name: "本机",
					online: true,
					last_started_at: "2026-12-13T10:00:00Z",
					sessions_seen: 2,
					sessions_failed: 0,
					list_truncated: false,
				},
			],
			leader: { owner: "cp-a", idle: false },
			data_range: { earliest: "2026-12-01T00:00:00Z" },
		}),
		listNodes: vi.fn().mockResolvedValue([{ id: "n1", name: "本机" }]),
		listProjects: vi.fn().mockResolvedValue([]),
		getUsageSession: vi.fn().mockResolvedValue(detail),
		listUsageTurns: vi.fn().mockResolvedValue({
			turns: [
				{
					turn_id: "a1",
					message_id: "a1",
					started_at: "2026-12-13T09:00:00Z",
					completed_at: "2026-12-13T09:01:00Z",
					duration_ms: 60_000,
					copied: false,
					engine: "opencode",
					model_id: "gpt-5",
					input_tokens: 10,
					output_tokens: 5,
					cost_micros: 250_000,
					cost_currency: "USD",
				},
			],
		}),
		verifyUsage: vi.fn().mockResolvedValue({
			source_turns: 1,
			stored_turns: 1,
			truncated: false,
			missing: [],
			extra: [],
			mismatched: [],
			repaired: false,
		}),
		...overrides,
	} as unknown as ApiClient;
}

function renderView(client: ApiClient) {
	return render(
		<ControlApiProvider client={client}>
			<UsageView />
		</ControlApiProvider>,
	);
}

afterEach(cleanup);

describe("UsageView", () => {
	it("renders totals, buckets and sessions", async () => {
		renderView(fakeClient());

		expect(await screen.findByText("1h0m")).toBeInTheDocument();
		expect(screen.getByText("16.9万")).toBeInTheDocument();
		expect(screen.getByText("4.6万")).toBeInTheDocument();
		expect(screen.getByText("修复构建")).toBeInTheDocument();
		expect(screen.getByText("$1.23")).toBeInTheDocument();
		expect(screen.getByText("leader cp-a")).toBeInTheDocument();
	});

	it("expands a session and runs verification", async () => {
		const client = fakeClient();
		renderView(client);

		fireEvent.click(await screen.findByText("修复构建"));
		expect(await screen.findByText("gpt-5")).toBeInTheDocument();

		fireEvent.click(screen.getByText("核对"));
		await waitFor(() =>
			expect(client.verifyUsage).toHaveBeenCalledWith({
				node_id: "n1",
				session_id: "s1",
				repair: false,
			}),
		);
		expect(await screen.findByText(/源端 1 轮/)).toBeInTheDocument();
	});

	it("surfaces load failures", async () => {
		renderView(fakeClient({ getUsageSummary: vi.fn().mockRejectedValue(new Error("网关不可用")) }));
		expect(await screen.findByRole("alert")).toHaveTextContent("网关不可用");
	});
});
