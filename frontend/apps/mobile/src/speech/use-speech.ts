import {
	createSpeechReader,
	DEFAULT_SPEECH_SETTINGS,
	type SpeechSettings,
	type SpeechTarget,
} from "@lework/api";
import { useEffect, useState } from "react";

import { useThemePreference } from "../theme/theme-context";
import { createMobileSpeechEngine } from "./engine";

// 全局只保留一个播放器：任何时刻只读一条消息或一个文件。
let currentSettings: SpeechSettings = DEFAULT_SPEECH_SETTINGS;
const reader = createSpeechReader(createMobileSpeechEngine(), () => currentSettings);

/**
 * useSpeech 把一个可朗读目标接进全局播放器。
 *
 * 文本每次变化都 sync 一次：流式回复还在增长时，已经完整的句子会先读出来。
 * 停止后不重启（再点一次才从头读），所以这里只同步、不自动开始。
 */
export function useSpeech(target: SpeechTarget): { speaking: boolean; toggle: () => void } {
	const { preferences } = useThemePreference();
	const [activeKey, setActiveKey] = useState<string | null>(reader.activeKey());

	useEffect(() => reader.subscribe(setActiveKey), []);

	useEffect(() => {
		currentSettings = { voiceID: preferences.speechVoiceID, rate: preferences.speechRate };
	}, [preferences.speechVoiceID, preferences.speechRate]);

	const { key, text, done, markdown } = target;

	useEffect(() => {
		reader.sync({ key, text, done, markdown });
	}, [key, text, done, markdown]);

	return {
		speaking: activeKey === target.key,
		toggle: () => reader.toggle(target),
	};
}
