"use client";

import { useSyncExternalStore } from "react";
import type { CacheSource, CacheStatus } from "./client";

const EMPTY: CacheStatus = Object.freeze({ offline: false, lastSyncedAt: null });
const emptyStatus = () => EMPTY;
const noopSubscribe = () => () => undefined;

/** useCacheStatus 订阅缓存状态；没有注入缓存时恒为在线。 */
export function useCacheStatus(cache: CacheSource | undefined): CacheStatus {
	return useSyncExternalStore(
		cache?.subscribe ?? noopSubscribe,
		cache?.getStatus ?? emptyStatus,
		emptyStatus,
	);
}
