"use client";

import { cn } from "@lework/ui/lib/utils";
import { ChevronRight, FileText, Folder, Loader2 } from "lucide-react";
import { type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { useControlApi } from "../context";
import type { FileInfo } from "../types";
import { cleanName, isSafeRelative, joinPath } from "./file-paths";

/** sortEntries 保证目录在前，同级按路径稳定排序。 */
function sortEntries(entries: FileInfo[]): FileInfo[] {
	return [...entries].sort((a, b) => {
		if (a.type !== b.type) return a.type === "directory" ? -1 : 1;
		return a.path.localeCompare(b.path);
	});
}

export interface FileTreeProps {
	nodeID: string;
	directory: string;
	selectedPath?: string;
	onSelectFile: (path: string) => void;
	/** 变化时清空缓存并重新加载根目录，用于刷新。 */
	reloadKey?: number;
	/** 外部打开的文件路径，自动逐级展开其上级目录。 */
	revealPath?: string;
	/** 配合 revealPath 支持重复打开同一路径时重新展开。 */
	revealKey?: number;
}

/**
 * FileTree 渲染工作区内的只读文件树。
 *
 * 每个目录只在首次展开时请求一次，其余层级复用缓存；节点或目录切换后
 * 旧请求的结果会被丢弃，避免把上一个节点的文件显示到新节点下。
 */
export function FileTree({
	nodeID,
	directory,
	selectedPath,
	onSelectFile,
	reloadKey,
	revealPath,
	revealKey,
}: FileTreeProps) {
	const { client } = useControlApi();
	const [cache, setCache] = useState<Record<string, FileInfo[]>>({});
	const [expanded, setExpanded] = useState<Record<string, true>>({});
	const [pending, setPending] = useState<Record<string, true>>({});
	const [error, setError] = useState<string | null>(null);
	const generation = useRef(0);

	const loadDir = useCallback(
		async (dir: string) => {
			if (!nodeID || !directory) return;
			if (dir !== "" && !isSafeRelative(dir)) {
				setError("文件路径超出了工作区范围。");
				return;
			}
			const request = generation.current;
			setPending((prev) => ({ ...prev, [dir]: true }));
			try {
				const entries = await client.listFiles(nodeID, directory, dir);
				if (request !== generation.current) return;
				setError(null);
				setCache((prev) => ({ ...prev, [dir]: entries }));
			} catch (caught) {
				if (request !== generation.current) return;
				setError(caught instanceof Error ? caught.message : "无法读取目录");
			} finally {
				if (request === generation.current) {
					setPending((prev) => {
						const next = { ...prev };
						delete next[dir];
						return next;
					});
				}
			}
		},
		[client, directory, nodeID],
	);

	useEffect(() => {
		generation.current += 1;
		setCache({});
		setExpanded({});
		setPending({});
		setError(null);
		void loadDir("");
	}, [loadDir, reloadKey]);

	useEffect(() => {
		// revealKey 只作为重复触发的信号，不参与路径计算。
		void revealKey;
		if (!revealPath) return;
		// 消息里可能给绝对路径：先按当前工作区目录归一化成相对路径。
		const target = revealPath.startsWith(`${directory}/`)
			? revealPath.slice(directory.length + 1)
			: revealPath;
		if (!isSafeRelative(target)) return;
		const parents = target.split("/").filter(Boolean).slice(0, -1);
		let cancelled = false;
		void (async () => {
			for (let index = 0; index < parents.length; index += 1) {
				if (cancelled) return;
				const dir = parents.slice(0, index + 1).join("/");
				setExpanded((prev) => ({ ...prev, [dir]: true }));
				await loadDir(dir);
			}
		})();
		return () => {
			cancelled = true;
		};
	}, [loadDir, revealKey, revealPath]);

	const toggleDir = (dir: string) => {
		if (!isSafeRelative(dir)) {
			setError("文件路径超出了工作区范围。");
			return;
		}
		if (expanded[dir]) {
			setExpanded((prev) => {
				const next = { ...prev };
				delete next[dir];
				return next;
			});
			return;
		}
		setExpanded((prev) => ({ ...prev, [dir]: true }));
		if (cache[dir] === undefined && !pending[dir]) void loadDir(dir);
	};

	const renderLevel = (dir: string, depth: number): ReactNode => {
		const entries = cache[dir];
		if (entries === undefined) {
			return pending[dir] ? (
				<div className="flex items-center gap-2 px-2 py-1.5 text-xs text-muted-foreground">
					<Loader2 className="size-3.5 animate-spin" /> 正在加载…
				</div>
			) : null;
		}
		if (entries.length === 0) {
			return (
				<p
					className="px-2 py-1.5 text-xs text-muted-foreground"
					style={{ paddingLeft: `${8 + depth * 14}px` }}
				>
					此目录为空
				</p>
			);
		}
		return sortEntries(entries).map((entry) => {
			const name = cleanName(entry.path);
			const full = joinPath(dir, entry.path);
			const isDir = entry.type === "directory";
			return (
				<div key={full}>
					<button
						type="button"
						onClick={() => {
							if (!isSafeRelative(entry.path) || !isSafeRelative(full)) {
								setError("文件路径超出了工作区范围。");
								return;
							}
							if (isDir) toggleDir(full);
							else onSelectFile(full);
						}}
						aria-expanded={isDir ? Boolean(expanded[full]) : undefined}
						className={cn(
							"flex w-full items-center gap-1.5 rounded-md py-1.5 pr-2 text-left text-xs hover:bg-muted",
							isDir && "font-medium",
							!isDir &&
								selectedPath === full &&
								"bg-[var(--lework-primary-softer)] text-[var(--lework-primary)]",
						)}
						style={{ paddingLeft: `${8 + depth * 14}px` }}
					>
						{isDir ? (
							<ChevronRight
								className={cn(
									"size-3.5 shrink-0 transition-transform",
									expanded[full] && "rotate-90",
								)}
							/>
						) : (
							<span className="size-3.5 shrink-0" />
						)}
						{isDir ? (
							<Folder className="size-3.5 shrink-0 text-[var(--lework-warning)]" />
						) : (
							<FileText className="size-3.5 shrink-0 text-muted-foreground" />
						)}
						<span className="truncate font-mono">{name}</span>
					</button>
					{isDir && expanded[full] ? renderLevel(full, depth + 1) : null}
				</div>
			);
		});
	};

	return (
		<div className="min-h-0 flex-1 overflow-y-auto p-1.5">
			{error ? (
				<p className="mb-1 rounded-md bg-destructive/5 px-2 py-1.5 text-[11px] text-destructive">
					{error}
				</p>
			) : null}
			{renderLevel("", 0)}
		</div>
	);
}
