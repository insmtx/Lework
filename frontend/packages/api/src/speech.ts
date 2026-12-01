/**
 * 朗读的共享纯逻辑：把流式 Markdown 切成可朗读的句子块，并按顺序喂给平台引擎。
 *
 * 放在 @lework/api 是因为移动端与 PC 端都要用同一套切句与排队规则；
 * 具体发声（expo-speech / speechSynthesis）留在各自宿主里。
 */

export interface SpeechSettings {
	voiceID: string | null;
	rate: number;
}

export const DEFAULT_SPEECH_SETTINGS: SpeechSettings = { voiceID: null, rate: 1 };

/** SPEECH_RATES 是两端共用的四档语速，避免各自定义不同的档位。 */
export const SPEECH_RATES = [0.75, 1, 1.25, 1.5] as const;

const RATE_MIN = 0.5;
const RATE_MAX = 2;
const MAX_CHUNK = 240;
const IDLE_FLUSH_MS = 1000;

/** normalizeSpeechRate 兜住存储里的旧值与手改值；非法值回默认，越界夹回范围。 */
export function normalizeSpeechRate(value: unknown): number {
	if (typeof value !== "number" || !Number.isFinite(value)) {
		return DEFAULT_SPEECH_SETTINGS.rate;
	}
	return Math.min(RATE_MAX, Math.max(RATE_MIN, value));
}

export interface SpeechFeeder {
	/** push 传入当前完整文本，只处理新增部分，返回已经完整、可以立刻朗读的句子块。 */
	push(text: string): string[];
	/** end 冲刷最后半句；不重置进度，流式暂停后仍可继续 push。 */
	end(): string[];
	reset(): void;
}

const SENTENCE_END = /[。！？?；;…\n]|!(?!\[)|\.(?=\s|$)/;
const FENCE_LINE = /^\s*(```|~~~)/;
const FENCE_PREFIX = /^\s*(`{1,2}|~{1,2})$/;

/**
 * createSpeechFeeder 逐块解析流式文本。
 *
 * 代码块按行识别，跨多次 push 也保持“是否在代码块内”的状态，避免把源码念出来。
 * 纯文本模式（markdown: false）只切句、不动符号，用于源码文件预览。
 */
export function createSpeechFeeder(options?: { markdown?: boolean }): SpeechFeeder {
	const markdown = options?.markdown ?? true;
	let consumed = 0;
	let inFence = false;
	let lineBuffer = "";
	let atLineStart = true;
	let buffer = "";

	function normalizeChunk(raw: string): string {
		if (!markdown) return raw.replace(/\s+/g, " ").trim();
		return raw
			.replace(/!\[[^\]]*]\([^)]*\)/g, " ")
			.replace(/\[([^\]]*)]\([^)]*\)/g, "$1")
			.replace(/https?:\/\/\S+/g, "链接")
			.replace(/`([^`]*)`/g, "$1")
			.replace(/(\*\*|__|~~|\*|_)/g, "")
			.replace(/(^|\s)(#{1,6}\s+|>\s+|[-*+]\s+|\d+[.)]\s+)/g, "$1")
			.replace(/\|/g, " ")
			.replace(/\s+/g, " ")
			.trim();
	}

	function splitLong(text: string): string[] {
		const parts: string[] = [];
		let rest = text;
		while (rest.length > MAX_CHUNK) {
			const window = rest.slice(0, MAX_CHUNK);
			const cut = Math.max(
				window.lastIndexOf("，"),
				window.lastIndexOf(","),
				window.lastIndexOf("、"),
				window.lastIndexOf(" "),
			);
			const end = cut > 0 ? cut + 1 : MAX_CHUNK;
			parts.push(rest.slice(0, end).trim());
			rest = rest.slice(end).trim();
		}
		if (rest !== "") parts.push(rest);
		return parts;
	}

	function emit(out: string[], raw: string): void {
		const text = normalizeChunk(raw);
		if (text !== "") out.push(...splitLong(text));
	}

	function drain(out: string[]): void {
		while (true) {
			const match = SENTENCE_END.exec(buffer);
			if (!match) return;
			const end = match.index + match[0].length;
			emit(out, buffer.slice(0, end));
			buffer = buffer.slice(end);
		}
	}

	function take(piece: string, newline: boolean, out: string[]): void {
		if (inFence) {
			lineBuffer += piece;
			if (!newline) return;
			if (FENCE_LINE.test(lineBuffer)) inFence = false;
			lineBuffer = "";
			atLineStart = true;
			return;
		}

		lineBuffer += piece;
		if (markdown && atLineStart) {
			// 行首的 ``` / ~~~ 可能被拆在两次 push 里：只看到一两个反引号时先等。
			if (FENCE_PREFIX.test(lineBuffer) && !newline) return;
			if (FENCE_LINE.test(lineBuffer)) {
				inFence = true;
				lineBuffer = "";
				atLineStart = true;
				return;
			}
		}

		if (lineBuffer !== "") {
			buffer += lineBuffer;
			lineBuffer = "";
			atLineStart = false;
		}
		if (newline) {
			buffer += "\n";
			atLineStart = true;
		}
		drain(out);
	}

	return {
		push(text) {
			const out: string[] = [];
			const delta = text.slice(consumed);
			consumed = text.length;
			let rest = delta;
			while (rest !== "") {
				const newline = rest.indexOf("\n");
				if (newline === -1) {
					take(rest, false, out);
					rest = "";
					continue;
				}
				take(rest.slice(0, newline), true, out);
				rest = rest.slice(newline + 1);
			}
			return out;
		},

		end() {
			const out: string[] = [];
			if (!inFence && lineBuffer !== "") {
				if (markdown && FENCE_LINE.test(lineBuffer)) {
					inFence = true;
				} else {
					buffer += lineBuffer;
				}
				lineBuffer = "";
			}
			if (!inFence && buffer !== "") {
				emit(out, buffer);
				buffer = "";
			}
			return out;
		},

		reset() {
			consumed = 0;
			inFence = false;
			lineBuffer = "";
			atLineStart = true;
			buffer = "";
		},
	};
}

export interface SpeechEngine {
	speak(text: string, settings: SpeechSettings, onDone: () => void): void;
	stop(): void;
}

export interface SpeechTarget {
	key: string;
	text: string;
	done: boolean;
	/** 默认按 Markdown 处理；纯文本文件传 false。 */
	markdown?: boolean;
}

export interface SpeechReader {
	toggle(target: SpeechTarget): void;
	sync(target: SpeechTarget): void;
	stop(): void;
	activeKey(): string | null;
	subscribe(listener: (key: string | null) => void): () => void;
}

/**
 * createSpeechReader 管理唯一的朗读目标与句子队列。
 *
 * 用代数计数器忽略停止/切换后迟到的 onDone：平台回调不保证在 cancel 之后
 * 不触发，少了它就会停不下来。流式目标静默 1 秒也冲刷尾句，兼容不下发
 * message.finish 的会话（如 Codex）。
 */
export function createSpeechReader(
	engine: SpeechEngine,
	getSettings: () => SpeechSettings,
): SpeechReader {
	let activeKey: string | null = null;
	let feeder = createSpeechFeeder();
	let queue: string[] = [];
	let busy = false;
	let generation = 0;
	let timer: ReturnType<typeof setTimeout> | null = null;
	const listeners = new Set<(key: string | null) => void>();

	function emit(): void {
		for (const listener of listeners) listener(activeKey);
	}

	function clearTimer(): void {
		if (timer !== null) {
			clearTimeout(timer);
			timer = null;
		}
	}

	function pump(): void {
		if (busy || queue.length === 0) return;
		const chunk = queue.shift();
		if (chunk === undefined) return;
		const gen = generation;
		busy = true;
		engine.speak(chunk, getSettings(), () => {
			if (gen !== generation) return;
			busy = false;
			pump();
		});
	}

	function enqueue(chunks: string[]): void {
		if (chunks.length === 0) return;
		queue.push(...chunks);
		pump();
	}

	function release(): void {
		generation++;
		clearTimer();
		queue = [];
		busy = false;
		if (activeKey !== null) engine.stop();
	}

	function feed(target: SpeechTarget): void {
		enqueue(feeder.push(target.text));
		clearTimer();
		if (target.done) {
			enqueue(feeder.end());
			return;
		}
		timer = setTimeout(() => {
			timer = null;
			enqueue(feeder.end());
		}, IDLE_FLUSH_MS);
	}

	function start(target: SpeechTarget): void {
		release();
		activeKey = target.key;
		feeder = createSpeechFeeder({ markdown: target.markdown ?? true });
		emit();
		feed(target);
	}

	function stopReader(): void {
		release();
		if (activeKey !== null) {
			activeKey = null;
			emit();
		}
	}

	return {
		toggle(target) {
			if (activeKey === target.key) {
				stopReader();
				return;
			}
			start(target);
		},

		sync(target) {
			if (activeKey !== target.key) return;
			feed(target);
		},

		stop() {
			stopReader();
		},

		activeKey() {
			return activeKey;
		},

		subscribe(listener) {
			listeners.add(listener);
			return () => {
				listeners.delete(listener);
			};
		},
	};
}
