import { resolveSpeechVoice, type SpeechEngine } from "@lework/api";
import * as Speech from "expo-speech";

// 系统的语音列表只缓存成功拿到的非空结果：Android 首次调用常返回空数组，
// 把它当成“音色不存在”会让用户选的音色永远被丢掉。
let availableVoiceIDs: Set<string> | null = null;
let loadingVoiceIDs = false;

function refreshVoiceIDs(): void {
	if (loadingVoiceIDs) return;
	loadingVoiceIDs = true;
	void Speech.getAvailableVoicesAsync()
		.then(
			(voices) => {
				if (voices.length > 0) {
					availableVoiceIDs = new Set(voices.map((voice) => voice.identifier));
				}
			},
			() => undefined,
		)
		.finally(() => {
			loadingVoiceIDs = false;
		});
}

refreshVoiceIDs();

/**
 * createMobileSpeechEngine 把系统 TTS 包成共享 reader 需要的同步引擎。
 *
 * 系统回调不保证只来一次（stop 之后仍可能触发 onStopped），这里统一收口，
 * 否则 reader 会把一句当成两句、或停不下来。iOS 对已卸载的音色会直接抛
 * 原生异常且不回调，所以用语音列表校验；列表没拿到时不拦截，交给系统回退。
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
			if (settings.voiceID !== null && availableVoiceIDs === null) refreshVoiceIDs();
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
