"use client";

import { useSyncExternalStore } from "react";

// 来源组件可能很多，但只有正在朗读那一个会登记；计数比维护 key 集合更直接。
let visibleCount = 0;
const listeners = new Set<() => void>();

function emit(): void {
	for (const listener of listeners) listener();
}

/** enterSpeechSource 标记“正在朗读的来源正显示在屏上”，返回离开函数。 */
export function enterSpeechSource(): () => void {
	visibleCount += 1;
	emit();
	let left = false;
	return () => {
		if (left) return;
		left = true;
		visibleCount -= 1;
		emit();
	};
}

export function speechSourceVisible(): boolean {
	return visibleCount > 0;
}

export function subscribeSpeechVisibility(listener: () => void): () => void {
	listeners.add(listener);
	return () => {
		listeners.delete(listener);
	};
}

/** useSpeechSourceVisible 供全局提示条判断是否让位给页内朗读按钮。 */
export function useSpeechSourceVisible(): boolean {
	return useSyncExternalStore(subscribeSpeechVisibility, speechSourceVisible, () => false);
}
