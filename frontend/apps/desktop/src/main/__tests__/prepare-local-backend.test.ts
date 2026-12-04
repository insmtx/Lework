import { expect, it } from "vitest";
import { resolveLocalBackendTarget } from "../../../scripts/prepare-local-backend.mjs";

it("maps desktop targets to Go build targets", () => {
	expect(resolveLocalBackendTarget(["--", "--win", "--x64"])).toEqual({
		goos: "windows",
		goarch: "amd64",
		ext: ".exe",
	});
	expect(resolveLocalBackendTarget(["--linux", "--arm64"])).toEqual({
		goos: "linux",
		goarch: "arm64",
		ext: "",
	});
	expect(resolveLocalBackendTarget(["--mac", "--arm64"])).toBeNull();
});
