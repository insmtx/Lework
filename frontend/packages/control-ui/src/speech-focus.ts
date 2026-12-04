"use client";

import { useSyncExternalStore } from "react";

// 提示条只能发信号、不能直接改会话面板的页签；计数器让面板在每次“回到原文”时重置。
let version = 0;
const listeners = new Set<() => void>();

/** focusSpeechSource 表示用户点了朗读提示条，宿主即将跳回原文。 */
export function focusSpeechSource(): void {
	version += 1;
	for (const listener of listeners) listener();
}

export function speechFocusVersion(): number {
	return version;
}

export function subscribeSpeechFocus(listener: () => void): () => void {
	listeners.add(listener);
	return () => {
		listeners.delete(listener);
	};
}

/** useSpeechFocus 供会话面板监听“回到原文”，把页签切回对话。 */
export function useSpeechFocus(): number {
	return useSyncExternalStore(subscribeSpeechFocus, speechFocusVersion, () => 0);
}
