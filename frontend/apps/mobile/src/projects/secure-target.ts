import * as SecureStore from "expo-secure-store";

import { createTargetStore, type TargetStore } from "./target";

/** createSecureTargetStore 复用系统安全存储记住上次的新任务目标。 */
export function createSecureTargetStore(): TargetStore {
	return createTargetStore({
		getItem: (key) => SecureStore.getItemAsync(key),
		setItem: (key, value) => SecureStore.setItemAsync(key, value),
	});
}
