import { describe, expect, it, vi } from "vitest";

import {
	createSpeechFeeder,
	createSpeechReader,
	DEFAULT_SPEECH_SETTINGS,
	normalizeSpeechRate,
	resolveSpeechVoice,
	type SpeechEngine,
	type SpeechSettings,
} from "./speech";

function collect(chunks: string[], options?: { markdown?: boolean }): string[] {
	const feeder = createSpeechFeeder(options);
	const out: string[] = [];
	for (const chunk of chunks) out.push(...feeder.push(chunk));
	out.push(...feeder.end());
	return out;
}

describe("normalizeSpeechRate", () => {
	it("合法值原样返回", () => {
		expect(normalizeSpeechRate(1.25)).toBe(1.25);
	});

	it("非法值回落 1，越界夹到 0.5–2", () => {
		expect(normalizeSpeechRate("fast")).toBe(1);
		expect(normalizeSpeechRate(Number.NaN)).toBe(1);
		expect(normalizeSpeechRate(0.1)).toBe(0.5);
		expect(normalizeSpeechRate(9)).toBe(2);
	});

	it("接受分段控件与存储传来的数字字符串", () => {
		expect(normalizeSpeechRate("0.75")).toBe(0.75);
		expect(normalizeSpeechRate("1.25")).toBe(1.25);
		expect(normalizeSpeechRate(" 1.5 ")).toBe(1.5);
		expect(normalizeSpeechRate("")).toBe(1);
	});
});

describe("resolveSpeechVoice", () => {
	it("未选音色时用系统默认", () => {
		expect(resolveSpeechVoice(null, ["a"])).toBeNull();
	});

	it("列表未就绪时不拦截已存音色", () => {
		expect(resolveSpeechVoice("a", null)).toBe("a");
	});

	it("音色存在时保留，不存在时回落默认", () => {
		expect(resolveSpeechVoice("a", ["a", "b"])).toBe("a");
		expect(resolveSpeechVoice("gone", ["a", "b"])).toBeNull();
	});
});

describe("createSpeechFeeder", () => {
	const text = "# 标题\n\n第一句。第二句！\n\n```ts\nconst a = 1;\n```\n\n第三句。";

	it("流式分块与一次性结果完全一致，且跳过代码块", () => {
		const oneShot = collect([text]);
		// push 收到的是“当前完整文本”，流式场景传入不断变长的前缀。
		const streamed = collect([text.slice(0, 10), text.slice(0, 40), text]);
		expect(streamed).toEqual(oneShot);
		expect(streamed.join(" ")).toContain("第三句。");
		expect(streamed.join(" ")).not.toContain("const a");
	});

	it("去掉 Markdown 标记、链接保留文字、图片丢弃", () => {
		const chunks = collect(["# 标题\n- 列表 **粗体** [链接](https://x.y) ![图](a.png) `code`"]);
		const joined = chunks.join(" ");
		expect(joined).toContain("标题");
		expect(joined).toContain("列表 粗体 链接 code");
		expect(joined).not.toContain("**");
		expect(joined).not.toContain("](");
		expect(joined).not.toContain("![");
	});

	it("裸 URL 读成「链接」", () => {
		const joined = collect(["看 https://example.com/a?b=c 这个"]).join(" ");
		expect(joined).toContain("链接");
		expect(joined).not.toContain("https");
	});

	it("URL 内的问号与分号不提前断句", () => {
		expect(collect(["看 https://example.com/a?b=c;d 这个"])).toEqual(["看 链接 这个"]);
	});

	it("围栏标记拆在两次 push 之间也不会念代码", () => {
		const fence = "前。\n```ts\nconst a = 1;\n```\n后。";
		const opening = collect([fence.slice(0, fence.indexOf("```ts") + 2), fence]);
		const closing = collect([fence.slice(0, fence.lastIndexOf("```") + 2), fence]);
		for (const chunks of [opening, closing]) {
			expect(chunks.join(" ")).toContain("后。");
			expect(chunks.join(" ")).not.toContain("const a");
		}
	});

	it("纯文本模式保留源码符号", () => {
		const joined = collect(["```\n|a|\n```"], { markdown: false }).join(" ");
		expect(joined).toContain("|a|");
		expect(joined).toContain("```");
	});

	it("超长无标点段落按 240 字封顶", () => {
		const chunks = collect(["字".repeat(500)]);
		expect(chunks.every((chunk) => chunk.length <= 240)).toBe(true);
		expect(chunks.join("")).toHaveLength(500);
	});

	it("空输入返回空数组", () => {
		expect(collect(["", "   \n"])).toEqual([]);
	});
});

function fakeEngine(): {
	engine: SpeechEngine;
	calls: Array<{ text: string; settings: SpeechSettings; done: () => void }>;
	stops: () => number;
} {
	const calls: Array<{ text: string; settings: SpeechSettings; done: () => void }> = [];
	let stops = 0;
	return {
		engine: {
			speak(text, settings, onDone) {
				calls.push({ text, settings, done: onDone });
			},
			stop() {
				stops++;
			},
		},
		calls,
		stops: () => stops,
	};
}

const settings: SpeechSettings = { voiceID: "voice-a", rate: 1.25 };

describe("createSpeechReader", () => {
	it("按块依次朗读，前一块结束才发下一块", () => {
		const { engine, calls } = fakeEngine();
		const reader = createSpeechReader(engine, () => settings);
		reader.toggle({ key: "a", text: "一。二。", done: true });
		expect(calls.map((call) => call.text)).toEqual(["一。"]);
		expect(calls[0]?.settings).toEqual(settings);
		calls[0]?.done();
		expect(calls.map((call) => call.text)).toEqual(["一。", "二。"]);
	});

	it("切换目标会停掉旧的，任何时刻只有一个活动目标", () => {
		const { engine, calls, stops } = fakeEngine();
		const reader = createSpeechReader(engine, () => settings);
		reader.toggle({ key: "a", text: "一。", done: true });
		reader.toggle({ key: "b", text: "三。", done: true });
		expect(stops()).toBe(1);
		expect(reader.activeKey()).toBe("b");
		expect(calls[calls.length - 1]?.text).toBe("三。");
	});

	it("停止后迟到的 onDone 不会续播", () => {
		const { engine, calls } = fakeEngine();
		const reader = createSpeechReader(engine, () => settings);
		reader.toggle({ key: "a", text: "一。二。", done: true });
		const first = calls[0];
		reader.stop();
		first?.done();
		expect(calls).toHaveLength(1);
		expect(reader.activeKey()).toBeNull();
	});

	it("切换目标后迟到的 onDone 不会顶掉新目标", () => {
		const { engine, calls } = fakeEngine();
		const reader = createSpeechReader(engine, () => settings);
		reader.toggle({ key: "a", text: "一。二。", done: true });
		reader.toggle({ key: "b", text: "三。", done: true });
		calls[0]?.done();
		expect(calls.map((call) => call.text)).toEqual(["一。", "三。"]);
		expect(reader.activeKey()).toBe("b");
	});

	it("读完最后一句后回到闲置并通知订阅者", () => {
		const { engine, calls } = fakeEngine();
		const reader = createSpeechReader(engine, () => settings);
		const seen: Array<string | null> = [];
		reader.subscribe((key) => seen.push(key));
		reader.toggle({ key: "a", text: "一。", done: true });
		calls[0]?.done();
		expect(seen).toEqual(["a", null]);
		expect(reader.activeKey()).toBeNull();
	});

	it("流式静默冲刷读完后也回到闲置", () => {
		vi.useFakeTimers();
		try {
			const { engine, calls } = fakeEngine();
			const reader = createSpeechReader(engine, () => settings);
			reader.toggle({ key: "a", text: "半句", done: false });
			vi.advanceTimersByTime(1000);
			calls[0]?.done();
			expect(reader.activeKey()).toBeNull();
		} finally {
			vi.useRealTimers();
		}
	});

	it("引擎同步抛错不会把队列卡死", () => {
		const spoken: string[] = [];
		const engine: SpeechEngine = {
			speak(text) {
				spoken.push(text);
				throw new Error("boom");
			},
			stop() {
				// 不需要停止
			},
		};
		const reader = createSpeechReader(engine, () => settings);
		reader.toggle({ key: "a", text: "一。二。", done: true });
		expect(spoken).toEqual(["一。", "二。"]);
		expect(reader.activeKey()).toBeNull();
	});

	it("流式增量只读新句子", () => {
		const { engine, calls } = fakeEngine();
		const reader = createSpeechReader(engine, () => settings);
		reader.toggle({ key: "a", text: "一。", done: false });
		calls[0]?.done();
		reader.sync({ key: "a", text: "一。二。", done: false });
		expect(calls[1]?.text).toBe("二。");
	});

	it("done=false 且静默 1 秒后冲刷最后半句", () => {
		vi.useFakeTimers();
		try {
			const { engine, calls } = fakeEngine();
			const reader = createSpeechReader(engine, () => settings);
			reader.toggle({ key: "a", text: "半句", done: false });
			expect(calls).toHaveLength(0);
			vi.advanceTimersByTime(1000);
			expect(calls[0]?.text).toBe("半句");
			reader.stop();
		} finally {
			vi.useRealTimers();
		}
	});

	it("done=true 立即读出尾句", () => {
		const { engine, calls } = fakeEngine();
		const reader = createSpeechReader(engine, () => settings);
		reader.toggle({ key: "a", text: "尾句", done: true });
		expect(calls[0]?.text).toBe("尾句");
	});

	it("订阅在开始与停止时收到 key 与 null", () => {
		const { engine } = fakeEngine();
		const reader = createSpeechReader(engine, () => settings);
		const seen: Array<string | null> = [];
		reader.subscribe((key) => seen.push(key));
		reader.toggle({ key: "a", text: "一。", done: true });
		reader.stop();
		expect(seen).toEqual(["a", null]);
	});

	it("保存朗读来源，停止后清空", () => {
		const { engine } = fakeEngine();
		const reader = createSpeechReader(engine, () => settings);
		const source = { href: "/session/n/s", label: "会话回复" };
		reader.toggle({ key: "a", text: "一。", done: true, source });
		expect(reader.activeSource()).toEqual(source);
		reader.stop();
		expect(reader.activeSource()).toBeNull();
	});

	it("切换目标与读完后不保留旧来源", () => {
		const { engine, calls } = fakeEngine();
		const reader = createSpeechReader(engine, () => settings);
		reader.toggle({ key: "a", text: "一。", done: true, source: { href: "/a", label: "A" } });
		reader.toggle({ key: "b", text: "二。", done: true, source: { href: "/b", label: "B" } });
		expect(reader.activeSource()).toEqual({ href: "/b", label: "B" });
		calls[1]?.done();
		expect(reader.activeSource()).toBeNull();
	});

	it("默认设置对象可直接使用", () => {
		expect(DEFAULT_SPEECH_SETTINGS).toEqual({ voiceID: null, rate: 1 });
	});
});
