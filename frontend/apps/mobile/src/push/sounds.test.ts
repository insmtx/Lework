import { existsSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { describe, expect, it } from "vitest";

import { APPROVAL_SOUND, COMPLETION_SOUND, PUSH_SOUND_FILES } from "./sounds";

describe("推送提示音资源", () => {
	it("每个提示音都随包打到 assets/sounds 下", () => {
		for (const name of PUSH_SOUND_FILES) {
			const path = fileURLToPath(new URL(`../../assets/sounds/${name}`, import.meta.url));
			expect(existsSync(path), `${name} 缺失`).toBe(true);
		}
	});

	// 提示音曾经只有 -10 dBFS，手机上开到最大也偏轻。峰值按 16-bit PCM
	// 直接量：低于约 -3 dBFS 就说明生成参数又被调小了。
	it("提示音峰值足够响", () => {
		for (const name of PUSH_SOUND_FILES) {
			const path = fileURLToPath(new URL(`../../assets/sounds/${name}`, import.meta.url));
			const wav = readFileSync(path);
			let peak = 0;
			for (let offset = 44; offset + 1 < wav.length; offset += 2) {
				peak = Math.max(peak, Math.abs(wav.readInt16LE(offset)));
			}
			expect(peak / 32_767, `${name} 峰值偏低`).toBeGreaterThan(0.7);
		}
	});

	// 渠道里的声音名必须是 expo-notifications 插件登记过的文件：漏登记时
	// Android 会静默回落到系统默认音，用户就听不出两类提醒的区别。
	it("每个提示音都登记在 expo-notifications 插件里", () => {
		const config = JSON.parse(
			readFileSync(fileURLToPath(new URL("../../app.json", import.meta.url)), "utf8"),
		) as { expo: { plugins: unknown[] } };
		const plugin = config.expo.plugins.find(
			(entry): entry is [string, { sounds?: string[] }] =>
				Array.isArray(entry) && entry[0] === "expo-notifications",
		);
		expect(plugin, "app.json 缺少 expo-notifications 插件配置").toBeDefined();

		const registered = plugin?.[1].sounds ?? [];
		for (const name of [APPROVAL_SOUND, COMPLETION_SOUND]) {
			expect(
				registered.some((entry) => entry.endsWith(`/${name}`)),
				`${name} 未登记在 sounds 数组`,
			).toBe(true);
		}
	});
});
