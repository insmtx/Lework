import {
	createSpeechReader,
	normalizeSpeechRate,
	type SpeechSettings,
	type SpeechSource,
	type SpeechTarget,
} from "@lework/api";
import { readStoredSpeechRate, readStoredSpeechVoice } from "@lework/store";
import { useEffect, useState, useSyncExternalStore } from "react";
import { createBrowserSpeechEngine } from "./speech-engine";
import { enterSpeechSource } from "./speech-visibility";

// 全局只保留一个播放器：任何时刻只读一条消息或一个文件。
let currentSettings: SpeechSettings = {
	voiceID: readStoredSpeechVoice(),
	rate: normalizeSpeechRate(readStoredSpeechRate()),
};

const reader = createSpeechReader(createBrowserSpeechEngine(), () => currentSettings);

/** setCurrentSpeechSettings 由设置页在用户改音色/语速后调用；下一句立即生效。 */
export function setCurrentSpeechSettings(settings: SpeechSettings): void {
	currentSettings = settings;
}

/**
 * useSpeech 把一个可朗读目标接进全局播放器。
 *
 * 文本变化时 sync：流式回复还在增长时先读完整句。这里不自动开始，
 * 也不再点一次后自动重播。
 */
export function useSpeech(target: SpeechTarget): { speaking: boolean; toggle: () => void } {
	const [activeKey, setActiveKey] = useState<string | null>(reader.activeKey());
	const { key, text, done, markdown } = target;
	const speaking = activeKey === key;

	useEffect(() => reader.subscribe(setActiveKey), []);

	// 来源仍在屏上时全局提示条让位给页内朗读按钮；卸载即视为离开原文。
	useEffect(() => (speaking ? enterSpeechSource() : undefined), [speaking]);

	useEffect(() => {
		reader.sync({ key, text, done, markdown });
	}, [key, text, done, markdown]);

	return {
		speaking,
		toggle: () => reader.toggle({ key, text, done, markdown }),
	};
}

/** useActiveSpeech 给全局提示条读取当前朗读目标；与 useSpeech 共用同一个播放器。 */
export function useActiveSpeech(): { source: SpeechSource | null; stop: () => void } {
	const key = useSyncExternalStore(reader.subscribe, reader.activeKey, () => null);
	return { source: key === null ? null : reader.activeSource(), stop: () => reader.stop() };
}
