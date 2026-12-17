import { type ComponentRef, useCallback, useRef, useState } from "react";
import type {
	LayoutChangeEvent,
	NativeScrollEvent,
	NativeSyntheticEvent,
	ScrollView,
} from "react-native";

import { isFarFromBottom, isNearBottom, isNearTop } from "./scroll";

/** 超过这段时间没有新的滚动事件，就认为用户这一次拖动/惯性已经结束。 */
const GESTURE_IDLE_MS = 300;

/** 程序化贴底后允许补滚的时长；超过就认为不是我们的滚动，不再干预。 */
const FOLLOW_RETRY_MS = 500;

/**
 * keepVisibleContent 交给 native 的 maintainVisibleContentPosition。
 *
 * 消息流不再虚拟化（见页面里的 ScrollView），但视口上方的行仍可能变高
 * （例如上方工具卡自动折叠）；开启后 native 在同一次布局提交里按第一个
 * 可见子视图的位移补正偏移，不经过 JS。iOS 与 Android 新架构都支持。
 */
export const keepVisibleContent = { minIndexForVisible: 0 } as const;

/** AutoFollowHandlers 是挂到列表上的滚动事件集合。 */
export interface AutoFollowHandlers {
	onContentSizeChange: (width: number, height: number) => void;
	onLayout: (event: LayoutChangeEvent) => void;
	onScroll: (event: NativeSyntheticEvent<NativeScrollEvent>) => void;
	onScrollBeginDrag: () => void;
	onScrollEndDrag: () => void;
	onMomentumScrollBegin: () => void;
	onMomentumScrollEnd: () => void;
}

/**
 * useAutoFollow 让消息流稳定地跟随底部。
 *
 * 消息流用普通 ScrollView 渲染，不用 FlatList：没有 getItemLayout 的虚拟列表
 * 会用「已测量行的平均高度」估算没渲染的行（视口上下的 spacer），而流式输出
 * 持续改变平均高度，spacer 就成倍伸缩，内容被顶上/顶下几十到几百像素，JS 再
 * 下一帧滚回来——表现就是来回跳。
 *
 * 贴底统一交给 scrollToEnd：普通 ScrollView 的原生实现直接取内容高度，是精确
 * 值；自己用「内容高度 − 视口高度」算，视口在转场、键盘、输入框长高时仍是旧值，
 * 就会刚好差一截停在半路。
 *
 * 首屏/切会话/键盘变化时视口和内容可能分几帧才稳定，程序化贴底偶尔会被原生
 * 夹短；滚动帧发现离底部仍远且刚才是我们发起的滚动时补一次，形成闭环。
 *
 * 跟随状态只看用户发起的手势帧（拖动与其惯性），程序化贴底产生的帧不参与判断。
 * 手势可能漏发结束事件，用 300ms 静默看门狗兜底。
 */
export function useAutoFollow({
	following,
	setFollowing,
	onAtBottom,
	onNearTop,
}: {
	/** 父级持有的跟随状态；它同时驱动「有新内容」提示。 */
	following: boolean;
	setFollowing: (following: boolean) => void;
	/** 滚动落到贴底位置时回调；调用方需自行节流。 */
	onAtBottom?: () => void;
	/** 用户手势滚动到顶部附近时回调；调用方自行防重入。 */
	onNearTop?: () => void;
}) {
	const listRef = useRef<ComponentRef<typeof ScrollView>>(null);
	// 离底部超过半屏时露出「回到底部」；滚动帧里更新，避免小幅上滑就弹按钮。
	const [farFromBottom, setFarFromBottom] = useState(false);
	// 同一帧内可能连续收到内容尺寸与滚动事件，同步镜像保证读到最新意图。
	const followingRef = useRef(following);
	followingRef.current = following;
	// 手指是否按在列表上；只用来避免用户拖动时抢滚动。
	const dragging = useRef(false);
	// 是否处于用户发起的滚动（拖动或惯性）；只有这些帧能改变跟随意图。
	const gesture = useRef(false);
	const lastScrollAt = useRef(0);
	// 最近一次程序化贴底的时间：只在这之后很短的时间内补滚，避免把漏发
	// 手势事件的用户滚动硬拽回底部。
	const followRequestedAt = useRef(0);

	// native 可能漏发 onScrollEndDrag，用「一段时间没有滚动事件」兜底解除手势状态。
	const releaseStaleGesture = useCallback(() => {
		if (!gesture.current && !dragging.current) return;
		if (Date.now() - lastScrollAt.current < GESTURE_IDLE_MS) return;
		gesture.current = false;
		dragging.current = false;
	}, []);

	const scrollToEnd = useCallback(() => {
		// 自动贴底不做动画：流式增量会让动画不断被重启，而且动画的中间帧
		// 会被误当成用户滚动。瞬时落到底反而更稳。
		listRef.current?.scrollToEnd({ animated: false });
	}, []);

	const scrollToLatest = useCallback(() => {
		followRequestedAt.current = Date.now();
		scrollToEnd();
	}, [scrollToEnd]);

	const applyScroll = useCallback(() => {
		releaseStaleGesture();
		if (!followingRef.current || dragging.current) return;
		scrollToLatest();
	}, [releaseStaleGesture, scrollToLatest]);

	const applyFollowing = useCallback(
		(next: boolean) => {
			if (followingRef.current === next) return;
			followingRef.current = next;
			setFollowing(next);
		},
		[setFollowing],
	);

	const handleScroll = useCallback(
		(event: NativeSyntheticEvent<NativeScrollEvent>) => {
			// 先按上一帧的时间判断手势是否已经静默结束，再刷新时间戳。
			releaseStaleGesture();
			const { contentOffset, contentSize, layoutMeasurement } = event.nativeEvent;
			lastScrollAt.current = Date.now();
			const metrics = {
				offsetY: contentOffset.y,
				contentHeight: contentSize.height,
				viewportHeight: layoutMeasurement.height,
			};
			const atBottom = isNearBottom(metrics);
			setFarFromBottom(isFarFromBottom(metrics));
			// 程序化贴底永远落在底部；首屏测量中的中间帧不能把跟随关掉。
			if (gesture.current) applyFollowing(atBottom);
			if (gesture.current && isNearTop(metrics)) onNearTop?.();
			if (atBottom) {
				onAtBottom?.();
				return;
			}
			// 刚由程序发起过贴底却停在半路（视口还在变化、原生夹短），补一次；
			// 不刷新计时，避免一直补不停。
			if (
				!gesture.current &&
				!dragging.current &&
				followingRef.current &&
				Date.now() - followRequestedAt.current < FOLLOW_RETRY_MS
			) {
				scrollToEnd();
			}
		},
		[applyFollowing, onAtBottom, onNearTop, releaseStaleGesture, scrollToEnd],
	);

	const handlers: AutoFollowHandlers = {
		onContentSizeChange: () => applyScroll(),
		onLayout: () => applyScroll(),
		onScroll: handleScroll,
		onScrollBeginDrag: () => {
			dragging.current = true;
			gesture.current = true;
			lastScrollAt.current = Date.now();
		},
		onScrollEndDrag: () => {
			dragging.current = false;
			// 惯性可能紧接着开始，手势状态在惯性结束或静默兜底时才解除。
			lastScrollAt.current = Date.now();
		},
		onMomentumScrollBegin: () => {
			// 惯性开始意味着拖动已经结束，只保留最终的贴底对齐。
			dragging.current = false;
			gesture.current = true;
			lastScrollAt.current = Date.now();
		},
		onMomentumScrollEnd: () => {
			gesture.current = false;
			lastScrollAt.current = Date.now();
			applyScroll();
		},
	};

	/** follow 恢复跟随并立即落到绝对底部。 */
	const follow = useCallback(() => {
		// 主动回到最新一条时，之前的拖动与未消化的落底意图都要让位。
		dragging.current = false;
		gesture.current = false;
		applyFollowing(true);
		setFarFromBottom(false);
		scrollToLatest();
	}, [applyFollowing, scrollToLatest]);

	/** reset 在切换会话时调用：恢复跟随，等首次内容长过后由尺寸事件落到底部。 */
	const reset = useCallback(() => {
		dragging.current = false;
		gesture.current = false;
		lastScrollAt.current = 0;
		setFarFromBottom(false);
		applyFollowing(true);
		// 新会话可能和旧会话内容高度相同、收不到尺寸事件；先贴一次当前内容，
		// 真正的消息到达后尺寸事件会再贴一次。
		scrollToLatest();
	}, [applyFollowing, scrollToLatest]);

	return { listRef, handlers, follow, reset, farFromBottom };
}
