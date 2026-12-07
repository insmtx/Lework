import { describe, expect, it } from "vitest";
import {
	claimPort,
	describeTunnelHTTPError,
	mergeCookieHeader,
	parseLoopbackPreviewURL,
	tunnelWebSocketURL,
} from "../preview-tunnel";

describe("parseLoopbackPreviewURL", () => {
	it("accepts http loopback URLs with an explicit port", () => {
		expect(parseLoopbackPreviewURL("http://localhost:5173/app")?.port).toBe(5173);
		expect(parseLoopbackPreviewURL("http://127.0.0.1:8080")?.port).toBe(8080);
		expect(parseLoopbackPreviewURL("http://[::1]:3000/")?.port).toBe(3000);
	});

	it("rejects non-http, non-loopback and portless URLs", () => {
		expect(parseLoopbackPreviewURL("https://localhost:5173")).toBeNull();
		expect(parseLoopbackPreviewURL("http://example.com:5173")).toBeNull();
		expect(parseLoopbackPreviewURL("http://localhost")).toBeNull();
		expect(parseLoopbackPreviewURL("http://localhost:80")).toBeNull();
		expect(parseLoopbackPreviewURL("not a url")).toBeNull();
	});
});

describe("mergeCookieHeader", () => {
	it("dedupes by name and keeps the last non-empty value", () => {
		expect(
			mergeCookieHeader([
				[
					{ name: "session", value: "old" },
					{ name: "theme", value: "dark" },
				],
				[
					{ name: "session", value: "new" },
					{ name: "empty", value: "" },
				],
			]),
		).toBe("session=new; theme=dark");
	});
});

describe("claimPort", () => {
	it("allows a free port, reuses the same node and rejects another node", () => {
		expect(claimPort(undefined, "node-a")).toBe("available");
		expect(claimPort("node-a", "node-a")).toBe("reuse");
		expect(claimPort("node-a", "node-b")).toBe("conflict");
	});
});

describe("tunnelWebSocketURL", () => {
	it("maps http to ws and appends the tunnel path", () => {
		expect(tunnelWebSocketURL("http://127.0.0.1:8787", "node-1", 5173)).toBe(
			"ws://127.0.0.1:8787/api/nodes/node-1/tunnel/5173/ws",
		);
		expect(tunnelWebSocketURL("https://cp.example.com", "n 1", 3000)).toBe(
			"wss://cp.example.com/api/nodes/n%201/tunnel/3000/ws",
		);
	});
});

describe("describeTunnelHTTPError", () => {
	it("explains login and the control-plane rejection codes", () => {
		expect(describeTunnelHTTPError(401, "")).toContain("登录");
		expect(describeTunnelHTTPError(404, '{"code":"not_found"}')).toContain("认领");
		expect(describeTunnelHTTPError(409, '{"code":"node_offline"}')).toContain("离线");
		expect(describeTunnelHTTPError(409, '{"code":"capability_unavailable"}')).toContain("升级");
		expect(describeTunnelHTTPError(409, '{"code":"tunnel_limit"}')).toContain("连接过多");
		expect(describeTunnelHTTPError(500, "boom")).toBe("控制面返回 HTTP 500。");
	});
});
