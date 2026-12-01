import { resolveSpeechVoice, type SpeechEngine } from "@lework/api";
import * as Speech from "expo-speech";

// 系统语音列表只加载一次；null 表示还没就绪，此时不拦截已存音色。
let availableVoiceIDs: Set<string> | null = null;
void Speech.getAvailableVoicesAsync().then(
	(voices) => {
		availableVoiceIDs = new Set(voices.map((voice) => voice.identifier));
	},
	() => undefined,
);

/**
 * createMobileSpeechEngine 把系统 TTS 包成共享 reader 需要的同步引擎。
 *
 * 系统回调不保证只来一次（stop 之后仍可能触发 onStopped），这里统一收口，
 * 否则 reader 会把一句当成两句、或停不下来。iOS 对已卸载的音色会直接抛
 * 原生异常且不回调，所以先用语音列表校验，缺了就退回系统默认。
 */
export function createMobileSpeechEngine(): SpeechEngine {
	return {
		speak(text, settings, onDone) {
			let settled = false;
			const finish = () => {
				if (settled) return;
				settled = true;
				onDone();
			};
			const voiceID = resolveSpeechVoice(
				settings.voiceID,
				availableVoiceIDs === null ? null : [...availableVoiceIDs],
			);
			Speech.speak(text, {
				rate: settings.rate,
				...(voiceID ? { voice: voiceID } : { language: "zh-CN" }),
				onDone: finish,
				onStopped: finish,
				onError: finish,
			});
		},
		stop() {
			void Speech.stop();
		},
	};
}
