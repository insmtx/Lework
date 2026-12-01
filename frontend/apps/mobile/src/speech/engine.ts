import type { SpeechEngine } from "@lework/api";
import * as Speech from "expo-speech";

/**
 * createMobileSpeechEngine 把系统 TTS 包成共享 reader 需要的同步引擎。
 *
 * 系统回调不保证只来一次（stop 之后仍可能触发 onStopped），这里统一收口，
 * 否则 reader 会把一句当成两句、或停不下来。选中音色时只传 voice：
 * 标识符由系统直接识别，不必等语音列表加载；未选时才指定中文。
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
			Speech.speak(text, {
				rate: settings.rate,
				...(settings.voiceID ? { voice: settings.voiceID } : { language: "zh-CN" }),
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
