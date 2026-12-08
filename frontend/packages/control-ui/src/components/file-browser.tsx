"use client";

import { Button } from "@lework/ui/components/ui/button";
import { useIsMobile } from "@lework/ui/hooks/use-mobile";
import { cn } from "@lework/ui/lib/utils";
import { FileCode2, Folder, Loader2, RefreshCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useControlApi } from "../context";
import type { FileReadResult } from "../types";
import { isSafeRelative } from "./file-paths";
import { FilePreview, isStreamedMedia } from "./file-preview";
import { FileTree } from "./file-tree";

interface FileBrowserProps {
	nodeID: string;
	/** 朗读提示条跳回该会话的地址。 */
	sourceHref: string;
	directory: string;
	/** 从消息里点进来的文件，相对会话目录。 */
	initialPath?: string;
	/** 变化时重新打开 initialPath，支持连续点击同一路径。 */
	requestKey?: number;
}

export function FileBrowser({
	nodeID,
	sourceHref,
	directory,
	initialPath,
	requestKey,
}: FileBrowserProps) {
	const isMobile = useIsMobile();
	const { client } = useControlApi();
	const [selected, setSelected] = useState<FileReadResult | null>(null);
	const [fileLoading, setFileLoading] = useState(false);
	const [fileError, setFileError] = useState<string | null>(null);
	const [reloadKey, setReloadKey] = useState(0);
	// 切换节点或目录后，旧的文件读取结果必须丢弃。
	const generation = useRef(0);

	useEffect(() => {
		generation.current += 1;
		setSelected(null);
		setFileLoading(false);
		setFileError(null);
	}, [nodeID, directory]);

	// 从消息里点文件进来：直接打开预览，树负责展开并定位到该文件。
	useEffect(() => {
		if (!initialPath) return;
		setFileError(null);
		setFileLoading(true);
		let cancelled = false;
		// 媒体只探测大小，文本按上限整份读取。
		const pending = isStreamedMedia(initialPath)
			? client.readFile(nodeID, directory, initialPath, 1)
			: client.readFile(nodeID, directory, initialPath);
		void pending
			.then(
				(result) => {
					if (!cancelled) setSelected(result);
				},
				(caught) => {
					if (!cancelled) setFileError(caught instanceof Error ? caught.message : "无法读取文件");
				},
			)
			.finally(() => {
				if (!cancelled) setFileLoading(false);
			});
		return () => {
			cancelled = true;
		};
	}, [client, nodeID, directory, initialPath, requestKey]);

	const openFile = async (path: string) => {
		if (!isSafeRelative(path)) return;
		// 每次点击都是一次新请求，晚到的旧结果不能覆盖新预览。
		const request = ++generation.current;
		setFileLoading(true);
		setFileError(null);
		try {
			const result = isStreamedMedia(path)
				? await client.readFile(nodeID, directory, path, 1)
				: await client.readFile(nodeID, directory, path);
			if (request === generation.current) setSelected(result);
		} catch (caught) {
			if (request !== generation.current) return;
			setFileError(caught instanceof Error ? caught.message : "无法读取文件");
		} finally {
			if (request === generation.current) setFileLoading(false);
		}
	};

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
						<Folder className="size-3.5 shrink-0 text-[var(--lework-warning)]" />
						<span className="min-w-0 flex-1 truncate text-[11px] text-muted-foreground">
							会话目录
						</span>
						<Button
							variant="ghost"
							size="icon-xs"
							onClick={() => setReloadKey((value) => value + 1)}
							aria-label="刷新文件"
						>
							<RefreshCw className="size-3.5" />
						</Button>
					</div>
					<FileTree
						nodeID={nodeID}
						directory={directory}
						selectedPath={selected?.path}
						onSelectFile={(path) => void openFile(path)}
						revealPath={initialPath}
						revealKey={requestKey}
						reloadKey={reloadKey}
					/>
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
								预览上限 50 MB，更大的文件请下载。
							</p>
						</div>
					) : (
						<FilePreview
							file={selected}
							sourceHref={sourceHref}
							onBack={isMobile ? () => setSelected(null) : undefined}
							downloadUrl={client.fileDownloadUrl(nodeID, directory, selected.path)}
						/>
					)}
				</div>
			)}
		</div>
	);
}
