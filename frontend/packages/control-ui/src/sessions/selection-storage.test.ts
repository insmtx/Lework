// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import {
	clearPersistedSelection,
	persistSelection,
	readPersistedSelection,
	SELECTION_STORAGE_KEY,
} from "./selection-storage";

afterEach(() => localStorage.clear());

describe("selection-storage", () => {
	it("往返读写选中会话", () => {
		persistSelection({ nodeID: "n1", sessionID: "s1" });
		expect(readPersistedSelection()).toEqual({ nodeID: "n1", sessionID: "s1" });

		clearPersistedSelection();
		expect(readPersistedSelection()).toBeNull();
	});

	it("损坏内容按没有处理", () => {
		localStorage.setItem(SELECTION_STORAGE_KEY, "{oops");
		expect(readPersistedSelection()).toBeNull();

		localStorage.setItem(SELECTION_STORAGE_KEY, JSON.stringify({ nodeID: "", sessionID: 3 }));
		expect(readPersistedSelection()).toBeNull();
	});
});
