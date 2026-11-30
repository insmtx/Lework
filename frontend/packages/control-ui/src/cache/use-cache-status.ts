"use client";

import { useSyncExternalStore } from "react";
import { useControlApi } from "../context";
import type { CacheSource, CacheStatus } from "./client";

const EMPTY: CacheStatus = Object.freeze({ offline: false, lastSyncedAt: null });
const emptyStatus = () => EMPTY;
const noopSubscribe = () => () => undefined;

/** useCacheStatus 订阅缓存状态；没有缓存时恒为在线。 */
export function useCacheStatus(cache: CacheSource | undefined): CacheStatus {
	return useSyncExternalStore(
		cache?.subscribe ?? noopSubscribe,
		cache?.getStatus ?? emptyStatus,
		emptyStatus,
	);
}

/** useCacheOffline 供组件按当前请求上下文判断是否需要禁用写操作。 */
export function useCacheOffline(): boolean {
	return useCacheStatus(useControlApi().cache).offline;
}
