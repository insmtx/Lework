const DB_NAME = "lework-offline-cache";
const STORE_NAME = "kv";

/**
 * KvStore 是离线缓存的底层键值接口。
 *
 * 单独抽出接口，是为了让缓存逻辑能在测试里跑内存实现：jsdom 没有
 * IndexedDB，而给测试装 fake-indexeddb 会多一个依赖。
 */
export interface KvStore {
	get<T>(key: string): Promise<T | null>;
	set<T>(key: string, value: T): Promise<void>;
	delete(key: string): Promise<void>;
	keys(prefix: string): Promise<string[]>;
	deletePrefix(prefix: string): Promise<void>;
}

/** createMemoryStore 供测试与无 IndexedDB 的运行时使用。 */
export function createMemoryStore(): KvStore {
	const data = new Map<string, unknown>();
	return {
		async get<T>(key: string): Promise<T | null> {
			return data.has(key) ? (data.get(key) as T) : null;
		},
		async set<T>(key: string, value: T): Promise<void> {
			data.set(key, value);
		},
		async delete(key: string): Promise<void> {
			data.delete(key);
		},
		async keys(prefix: string): Promise<string[]> {
			return [...data.keys()].filter((key) => key.startsWith(prefix));
		},
		async deletePrefix(prefix: string): Promise<void> {
			for (const key of [...data.keys()]) {
				if (key.startsWith(prefix)) data.delete(key);
			}
		},
	};
}

function openDatabase(): Promise<IDBDatabase> {
	return new Promise((resolve, reject) => {
		const request = indexedDB.open(DB_NAME, 1);
		request.onupgradeneeded = () => {
			const db = request.result;
			if (!db.objectStoreNames.contains(STORE_NAME)) db.createObjectStore(STORE_NAME);
		};
		request.onsuccess = () => resolve(request.result);
		request.onerror = () => reject(request.error ?? new Error("无法打开离线缓存数据库"));
	});
}

function createIndexedDbStore(db: IDBDatabase): KvStore {
	const request = <T>(
		mode: IDBTransactionMode,
		run: (store: IDBObjectStore) => IDBRequest<T>,
	): Promise<T> =>
		new Promise((resolve, reject) => {
			const tx = db.transaction(STORE_NAME, mode);
			const result = run(tx.objectStore(STORE_NAME));
			result.onsuccess = () => resolve(result.result);
			result.onerror = () => reject(result.error ?? new Error("IndexedDB 请求失败"));
		});

	return {
		async get<T>(key: string): Promise<T | null> {
			const value = await request<unknown>("readonly", (store) => store.get(key));
			return (value ?? null) as T | null;
		},
		async set<T>(key: string, value: T): Promise<void> {
			await request("readwrite", (store) => store.put(value, key));
		},
		async delete(key: string): Promise<void> {
			await request("readwrite", (store) => store.delete(key));
		},
		async keys(prefix: string): Promise<string[]> {
			const keys = await request<IDBValidKey[]>("readonly", (store) => store.getAllKeys());
			return keys.map(String).filter((key) => key.startsWith(prefix));
		},
		async deletePrefix(prefix: string): Promise<void> {
			await new Promise<void>((resolve, reject) => {
				const tx = db.transaction(STORE_NAME, "readwrite");
				const store = tx.objectStore(STORE_NAME);
				const keys = store.getAllKeys();
				keys.onsuccess = () => {
					for (const key of keys.result) {
						if (String(key).startsWith(prefix)) store.delete(key);
					}
				};
				tx.oncomplete = () => resolve();
				tx.onerror = () => reject(tx.error ?? new Error("IndexedDB 事务失败"));
			});
		},
	};
}

/** createCacheStore 懒打开 IndexedDB；打不开时退化为内存实现，保证在线使用不受影响。 */
export function createCacheStore(): KvStore {
	let opened: Promise<KvStore> | null = null;
	const resolve = (): Promise<KvStore> => {
		opened ??=
			typeof indexedDB === "undefined"
				? Promise.resolve(createMemoryStore())
				: openDatabase()
						.then(createIndexedDbStore)
						.catch(() => createMemoryStore());
		return opened;
	};

	return {
		async get<T>(key: string): Promise<T | null> {
			return (await resolve()).get<T>(key);
		},
		async set<T>(key: string, value: T): Promise<void> {
			return (await resolve()).set(key, value);
		},
		async delete(key: string): Promise<void> {
			return (await resolve()).delete(key);
		},
		async keys(prefix: string): Promise<string[]> {
			return (await resolve()).keys(prefix);
		},
		async deletePrefix(prefix: string): Promise<void> {
			return (await resolve()).deletePrefix(prefix);
		},
	};
}
