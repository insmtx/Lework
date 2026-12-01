import { COMPLETION_SOUND_DATA_URI } from "./completion-sound-data";

/** 与移动端一致：成功率/失败都提示，interrupted 是用户自己点的停止。 */
export function isCompletionEvent(type: string): boolean {
	return type === "session.execution.succeeded" || type === "session.execution.failed";
}

// 与推送通知器的去重窗口一致：重投递的同一终态不重复响，不同会话互不影响。
const DEDUPE_WINDOW_MS = 2 * 60_000;
const DEDUPE_LIMIT = 64;

let audio: HTMLAudioElement | null = null;
const lastPlayed = new Map<string, number>();

/**
 * playCompletionSound 在页面内播放一次完成提示音。
 *
 * key 标识一次执行终态（节点 + 会话 + 事件类型）；浏览器按自动播放策略
 * 拒绝时静默，声音只是提示，不能打断事件处理。
 */
export function playCompletionSound(key: string, now = Date.now()): void {
	const last = lastPlayed.get(key);
	if (last !== undefined && now - last < DEDUPE_WINDOW_MS) return;
	if (lastPlayed.size >= DEDUPE_LIMIT) {
		for (const [seenKey, at] of lastPlayed) {
			if (now - at >= DEDUPE_WINDOW_MS) lastPlayed.delete(seenKey);
		}
	}
	lastPlayed.set(key, now);
	if (typeof Audio === "undefined") return;

	try {
		audio ??= new Audio(COMPLETION_SOUND_DATA_URI);
		audio.currentTime = 0;
		void Promise.resolve(audio.play()).catch((_error) => {
			// 自动播放策略拒绝时静默：声音只是提示，不影响事件处理。
		});
	} catch {
		// 没有可用 play() 的环境（极旧浏览器、测试桩）同样静默。
	}
}
