import { describe, expect, it } from "vitest";
import { LOCAL_BACKEND_URL } from "../local-backend";
import { resolveUpstreams } from "../upstreams";

describe("resolveUpstreams", () => {
	it("uses the local backend URL and ignores LEWORK_CONTROL_PLANE_URL in local mode", () => {
		expect(
			resolveUpstreams({ backend: "local" }, "http://127.0.0.1:47831", {
				LEWORK_CONTROL_PLANE_URL: "https://remote.example.com",
			}),
		).toMatchObject({ controlPlaneBaseURL: "http://127.0.0.1:47831" });
	});

	it("falls back to the fixed local backend URL when no sidecar is running", () => {
		expect(
			resolveUpstreams(
				{ backend: "local", controlPlaneBaseURL: "https://saved.example.com" },
				null,
				{
					LEWORK_CONTROL_PLANE_URL: "https://remote.example.com",
				},
			),
		).toMatchObject({ controlPlaneBaseURL: LOCAL_BACKEND_URL });
	});

	it("lets LEWORK_CONTROL_PLANE_URL override the saved remote address", () => {
		expect(
			resolveUpstreams(
				{ backend: "remote", controlPlaneBaseURL: "https://saved.example.com" },
				null,
				{
					LEWORK_CONTROL_PLANE_URL: "https://env.example.com",
				},
			),
		).toMatchObject({ controlPlaneBaseURL: "https://env.example.com" });
	});

	it("keeps the legacy /v1 upstream fallback", () => {
		expect(resolveUpstreams({ backend: "remote" }, null, {}).apiBaseURL).toBe(
			"http://localhost:8080/v1",
		);
	});
});
