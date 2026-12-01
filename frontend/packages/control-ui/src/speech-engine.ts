import type { SpeechEngine } from "@lework/api";

/**
 * createBrowserSpeechEngine 用浏览器/Electron 的系统语音朗读。
 *
 * 音色在每句朗读时现查：语音列表是异步就绪的，存了标识符但列表还没到时
 * 退回系统默认即可，不必让 speak 变成异步。onend/onerror 统一收口，
 * 避免 Chrome 在 cancel 后仍触发回调导致续播。
 */
export function createBrowserSpeechEngine(): SpeechEngine {
	return {
		speak(text, settings, onDone) {
			const synth = typeof window === "undefined" ? undefined : window.speechSynthesis;
			if (!synth || typeof SpeechSynthesisUtterance === "undefined") {
				onDone();
				return;
			}
			const utterance = new SpeechSynthesisUtterance(text);
			utterance.rate = settings.rate;
			const voice = settings.voiceID
				? synth.getVoices().find((item) => item.voiceURI === settings.voiceID)
				: undefined;
			if (voice) utterance.voice = voice;
			else utterance.lang = "zh-CN";
			let finished = false;
			const finish = () => {
				if (finished) return;
				finished = true;
				onDone();
			};
			utterance.onend = finish;
			utterance.onerror = finish;
			synth.speak(utterance);
		},
		stop() {
			if (typeof window !== "undefined") window.speechSynthesis?.cancel();
		},
	};
}
