"use client";

import { Button } from "@lework/ui/components/ui/button";
import { useIsMobile } from "@lework/ui/hooks/use-mobile";
import { cn } from "@lework/ui/lib/utils";
import { ChevronRight, FileCode2, FileText, Folder, Loader2, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useControlApi } from "../context";
import type { FileInfo, FileReadResult } from "../types";
import { cleanName, isSafeRelative, joinPath, parentPath } from "./file-paths";
import { FilePreview } from "./file-preview";

interface FileBrowserProps {
	nodeID: string;
	directory: string;
	/** 从消息里点进来的文件，相对会话目录。 */
	initialPath?: string;
	/** 变化时重新打开 initialPath，支持连续点击同一路径。 */
	requestKey?: number;
}

export function FileBrowser({ nodeID, directory, initialPath, requestKey }: FileBrowserProps) {
	const isMobile = useIsMobile();
	const { client } = useControlApi();
	const [path, setPath] = useState("");
	const [entries, setEntries] = useState<FileInfo[]>([]);
	const [loading, setLoading] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const [selected, setSelected] = useState<FileReadResult | null>(null);
	const [fileLoading, setFileLoading] = useState(false);
	const [fileError, setFileError] = useState<string | null>(null);
	// initialPath 打开期间列表刷新不能清掉正在读取的文件。
	const opening = useRef(false);

	const load = useCallback(async () => {
		setLoading(true);
		setError(null);
		try {
			const result = await client.listFiles(nodeID, directory, path);
			setEntries(
				[...result].sort((a, b) => {
					if (a.type !== b.type) return a.type === "directory" ? -1 : 1;
					return a.path.localeCompare(b.path);
				}),
			);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法列出文件");
		} finally {
			setLoading(false);
		}
	}, [client, nodeID, directory, path]);

	useEffect(() => {
		if (!opening.current) setSelected(null);
		setFileError(null);
		void load();
	}, [load]);

	// 从消息里点文件进来：按父目录展开列表，同时读取目标文件。
	useEffect(() => {
		if (!initialPath) return;
		const parent = initialPath.includes("/")
			? initialPath.slice(0, initialPath.lastIndexOf("/"))
			: "";
		opening.current = true;
		setPath(parent);
		setFileError(null);
		setFileLoading(true);
		let cancelled = false;
		void client
			.readFile(nodeID, directory, initialPath)
			.then(
				(result) => {
					if (!cancelled) setSelected(result);
				},
				(caught) => {
					if (!cancelled) setFileError(caught instanceof Error ? caught.message : "无法读取文件");
				},
			)
			.finally(() => {
				if (!cancelled) {
					opening.current = false;
					setFileLoading(false);
				}
			});
		return () => {
			cancelled = true;
		};
	}, [client, nodeID, directory, initialPath, requestKey]);

	const openFile = async (entryPath: string) => {
		setFileLoading(true);
		setFileError(null);
		try {
			const result = await client.readFile(nodeID, directory, joinPath(path, entryPath));
			setSelected(result);
		} catch (caught) {
			setFileError(caught instanceof Error ? caught.message : "无法读取文件");
		} finally {
			setFileLoading(false);
		}
	};

	const segments = path.split("/").filter(Boolean);
	const crumbs = segments.map((segment, index) => ({
		segment,
		path: segments.slice(0, index + 1).join("/"),
	}));
	// 手机屏幕只有单栏：有选中文件时让预览占满，返回按钮回到列表。
	const showPreviewOnly = isMobile && selected !== null;
	const showListOnly = isMobile && selected === null;

	return (
		<div className="flex min-h-0 flex-1">
			{showPreviewOnly ? null : (
				<div
					className={cn(
						"flex flex-col bg-[var(--lework-surface-soft)]",
						isMobile ? "min-h-0 flex-1 border-r-0" : "w-72 shrink-0",
					)}
				>
					<div className="flex items-center gap-1 border-b px-2 py-2">
						<Button variant="ghost" size="icon-xs" onClick={() => setPath("")} title="会话根目录">
							<Folder className="size-3.5" />
						</Button>
						<div className="flex min-w-0 flex-1 items-center overflow-hidden text-[11px] text-muted-foreground">
							<button
								type="button"
								className="shrink-0 hover:text-foreground"
								onClick={() => setPath("")}
							>
								根目录
							</button>
							{crumbs.map((crumb) => (
								<span key={crumb.path} className="flex min-w-0 items-center">
									<ChevronRight className="size-3 shrink-0" />
									<button
										type="button"
										className="truncate hover:text-foreground"
										onClick={() => setPath(crumb.path)}
									>
										{crumb.segment}
									</button>
								</span>
							))}
						</div>
						<Button
							variant="ghost"
							size="icon-xs"
							onClick={() => void load()}
							disabled={loading}
							aria-label="刷新文件"
						>
							<RefreshCw className={cn("size-3.5", loading && "animate-spin")} />
						</Button>
					</div>
					<div className="min-h-0 flex-1 overflow-y-auto p-1.5">
						{path ? (
							<button
								type="button"
								className="mb-0.5 flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs text-muted-foreground hover:bg-muted"
								onClick={() => setPath(parentPath(path))}
							>
								<ChevronRight className="size-3 rotate-180" /> ..
							</button>
						) : null}
						{error ? (
							<p className="p-2 text-xs text-destructive">{error}</p>
						) : loading && entries.length === 0 ? (
							<div className="flex items-center gap-2 p-2 text-xs text-muted-foreground">
								<Loader2 className="size-3.5 animate-spin" /> 正在加载
							</div>
						) : entries.length === 0 ? (
							<p className="p-2 text-xs text-muted-foreground">空目录</p>
						) : (
							entries.map((entry) => (
								<button
									type="button"
									key={entry.path}
									onClick={() => {
										if (!isSafeRelative(entry.path)) return;
										if (entry.type === "directory") {
											setPath(joinPath(path, entry.path));
										} else {
											void openFile(entry.path);
										}
									}}
									className={cn(
										"mb-0.5 flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs hover:bg-muted",
										entry.type === "directory" && "font-medium",
									)}
								>
									{entry.type === "directory" ? (
										<Folder className="size-3.5 shrink-0 text-[var(--lework-warning)]" />
									) : (
										<FileText className="size-3.5 shrink-0 text-muted-foreground" />
									)}
									<span className="truncate font-mono">{cleanName(entry.path)}</span>
								</button>
							))
						)}
					</div>
				</div>
			)}

			{showListOnly ? null : (
				<div className="min-w-0 flex-1 overflow-auto">
					{fileLoading ? (
						<div className="flex items-center gap-2 p-4 text-sm text-muted-foreground">
							<Loader2 className="size-4 animate-spin" /> 正在读取文件
						</div>
					) : fileError ? (
						<div className="m-4 rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive">
							{fileError}
						</div>
					) : !selected ? (
						<div className="m-auto max-w-sm p-6 text-center">
							<FileCode2 className="mx-auto mb-3 size-8 text-muted-foreground/50" />
							<h3 className="text-sm font-medium">浏览会话目录</h3>
							<p className="mt-1 text-xs text-muted-foreground">
								文件通过节点 agent 读取，单次上限 512 KiB。
							</p>
						</div>
					) : (
						<FilePreview
							file={selected}
							onBack={isMobile ? () => setSelected(null) : undefined}
							downloadUrl={client.fileDownloadUrl(nodeID, directory, selected.path)}
						/>
					)}
				</div>
			)}
		</div>
	);
}
