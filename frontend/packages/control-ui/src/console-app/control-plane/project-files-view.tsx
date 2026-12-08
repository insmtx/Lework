"use client";

import { Button } from "@lework/ui/components/ui/button";
import { useIsMobile } from "@lework/ui/hooks/use-mobile";
import { cn } from "@lework/ui/lib/utils";
import { Loader2, RefreshCw } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { FilePreview, isStreamedMedia } from "../../components/file-preview";
import { FileTree } from "../../components/file-tree";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";
import type { FileReadResult, NodeView, ProjectSummary } from "../../types";
import { workspaceFilesPath } from "../routes";
import { projectNodeCanonical, resolveProjectNode } from "./project-node";

/** baseName 取路径最后一段，兼容 Windows 分隔符。 */
function baseName(path: string): string {
	const parts = path.split(/[\\/]/).filter(Boolean);
	return parts[parts.length - 1] ?? path;
}

/**
 * ProjectFilesView 是项目级别的只读文件树。
 *
 * 目录按需展开，每个层级只请求一次；文件内容与下载仍由节点 agent 提供，
 * 页面仅缓存本次浏览的结果，不复制任何文件状态。
 */
export function ProjectFilesView({
	projectKey,
	onBack,
	sourceHref,
}: {
	projectKey: string;
	onBack: () => void;
	/** 朗读提示条跳回地址；内嵌控制面的文件页是查询参数路由，由宿主注入。 */
	sourceHref?: string;
}) {
	const { client } = useControlApi();
	const isMobile = useIsMobile();
	const [project, setProject] = useState<ProjectSummary | null>(null);
	const [nodes, setNodes] = useState<NodeView[]>([]);
	const [loading, setLoading] = useState(true);
	const [error, setError] = useState<string | null>(null);
	const [selectedNodeID, setSelectedNodeID] = useState<string | null>(null);
	const [reloadKey, setReloadKey] = useState(0);
	const [selected, setSelected] = useState<FileReadResult | null>(null);
	const [fileLoading, setFileLoading] = useState(false);
	const [fileError, setFileError] = useState<string | null>(null);
	// 节点切换或刷新后，旧的文件读取结果必须丢弃，避免显示上一个节点的内容。
	const generation = useRef(0);
	// 初次进入可浏览状态时没有旧内容要清；跳过重置，避免把刚发起的读取
	// 当成上一节点的结果丢弃（测试里观察到「点击早于被动副作用」时会命中）。
	const browseInitialized = useRef(false);

	useEffect(() => {
		let cancelled = false;
		setLoading(true);
		Promise.all([client.listProjects(), client.listNodes()])
			.then(([projects, nodeList]) => {
				if (cancelled) return;
				setNodes(nodeList);
				const found = projects.find((item) => item.key === projectKey) ?? null;
				setProject(found);
				if (!found) {
					setError("没有找到这个项目，它可能已从节点上移除。");
					return;
				}
				setSelectedNodeID(resolveProjectNode(found)?.node.node_id ?? null);
			})
			.catch((caught) => {
				if (cancelled) return;
				setError(caught instanceof Error ? caught.message : "无法加载项目");
			})
			.finally(() => {
				if (!cancelled) setLoading(false);
			});
		return () => {
			cancelled = true;
		};
	}, [client, projectKey]);

	const canonical =
		project && selectedNodeID ? projectNodeCanonical(project, selectedNodeID) : null;
	const selectedProjectNode = useMemo(
		() => project?.nodes.find((node) => node.node_id === selectedNodeID) ?? null,
		[project, selectedNodeID],
	);
	const canBrowse = Boolean(selectedProjectNode?.online && canonical);

	useEffect(() => {
		if (!canBrowse) return;
		if (!browseInitialized.current) {
			browseInitialized.current = true;
			return;
		}
		generation.current += 1;
		setSelected(null);
		setFileLoading(false);
		setFileError(null);
	}, [canBrowse, canonical, selectedNodeID]);

	const openFile = async (path: string) => {
		if (!selectedNodeID || !canonical) return;
		const request = generation.current;
		setFileLoading(true);
		setFileError(null);
		try {
			const file = isStreamedMedia(path)
				? await client.readFile(selectedNodeID, canonical, path, 1)
				: await client.readFile(selectedNodeID, canonical, path);
			if (request === generation.current) setSelected(file);
		} catch (caught) {
			if (request !== generation.current) return;
			setFileError(caught instanceof Error ? caught.message : "无法读取文件");
		} finally {
			if (request === generation.current) setFileLoading(false);
		}
	};

	const reload = () => {
		generation.current += 1;
		setSelected(null);
		setFileLoading(false);
		setFileError(null);
		setReloadKey((value) => value + 1);
	};

	const nodeName = (nodeID: string) =>
		nodes.find((node) => node.id === nodeID)?.name ?? nodeID.slice(0, 8);

	if (error) {
		return (
			<div className="flex h-full flex-col items-center justify-center gap-3 bg-[var(--lework-app-bg)] p-6 text-center">
				<p className="text-sm text-[var(--lework-text-muted)]">{error}</p>
				<Button variant="outline" onClick={onBack}>
					返回项目
				</Button>
			</div>
		);
	}

	if (loading) {
		return (
			<div className="flex h-full items-center justify-center gap-2 bg-[var(--lework-app-bg)] text-sm text-[var(--lework-text-muted)]">
				<Loader2 className="size-4 animate-spin" /> 正在载入文件…
			</div>
		);
	}

	if (project && !canBrowse) {
		return (
			<div className="flex h-full flex-col items-center justify-center gap-3 bg-[var(--lework-app-bg)] p-6 text-center">
				<p className="text-sm text-[var(--lework-text-muted)]">没有在线节点，无法浏览文件。</p>
				<Button variant="outline" onClick={onBack}>
					返回项目
				</Button>
			</div>
		);
	}

	const displayName = project
		? project.alias?.trim() || baseName(project.canonical) || project.id
		: "";
	const crumbSource = selected?.path ?? "";
	const crumbs = crumbSource.split("/").filter(Boolean);
	const showPreviewOnly = isMobile && selected !== null;
	const showListOnly = isMobile && selected === null && !fileLoading && !fileError;

	return (
		<div className="lework-page">
			<PageHeader
				onBack={onBack}
				backLabel="返回项目"
				title={displayName}
				description={canonical ?? ""}
				meta={
					<nav aria-label="面包屑" className="flex min-w-0 items-center gap-1">
						<span className="truncate text-[var(--lework-text-strong)]">{displayName}</span>
						{crumbs.map((segment, index) => (
							<span
								// 面包屑只是展示路径；同名目录用下标区分。
								key={`${segment}-${index}`}
								className="flex min-w-0 items-center gap-1 text-[11px]"
							>
								<span aria-hidden className="text-[var(--lework-text-subtle)]">
									/
								</span>
								<span className="truncate font-mono text-[var(--lework-text-muted)]">
									{segment}
								</span>
							</span>
						))}
					</nav>
				}
				actions={
					<>
						{project && project.nodes.length > 1 ? (
							<select
								aria-label="选择节点"
								className="lework-select max-w-40"
								value={selectedNodeID ?? ""}
								onChange={(event) => setSelectedNodeID(event.target.value)}
							>
								{project.nodes.map((node) => (
									<option key={node.node_id} value={node.node_id} disabled={!node.online}>
										{nodeName(node.node_id)}
										{node.online ? "" : "（离线）"}
									</option>
								))}
							</select>
						) : null}
						<Button variant="ghost" size="icon-sm" onClick={reload} aria-label="刷新文件">
							<RefreshCw className="size-3.5" />
						</Button>
					</>
				}
			/>

			<div className="lework-page-body min-h-0 flex-1">
				<div className="lework-card flex min-h-0 flex-1 overflow-hidden">
					{showPreviewOnly ? null : (
						<div
							className={cn(
								"flex flex-col bg-[var(--lework-surface-soft)]",
								isMobile ? "min-h-0 flex-1 border-r-0" : "w-72 shrink-0",
							)}
						>
							<FileTree
								nodeID={selectedNodeID ?? ""}
								directory={canonical ?? ""}
								selectedPath={selected?.path}
								onSelectFile={(path) => void openFile(path)}
								reloadKey={reloadKey}
							/>
						</div>
					)}

					{showListOnly ? null : (
						<div className="min-w-0 flex-1 overflow-auto">
							{fileLoading ? (
								<div className="flex items-center gap-2 p-4 text-sm text-muted-foreground">
									<Loader2 className="size-4 animate-spin" /> 正在读取文件…
								</div>
							) : fileError ? (
								<div className="m-4 rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-xs text-destructive">
									{fileError}
								</div>
							) : !selected ? (
								<div className="m-auto max-w-sm p-6 text-center text-sm text-muted-foreground">
									选择一个文件查看内容
								</div>
							) : (
								<FilePreview
									file={selected}
									sourceHref={sourceHref ?? workspaceFilesPath(projectKey)}
									onBack={isMobile ? () => setSelected(null) : undefined}
									downloadUrl={
										selectedNodeID && canonical
											? client.fileDownloadUrl(selectedNodeID, canonical, selected.path)
											: undefined
									}
								/>
							)}
						</div>
					)}
				</div>
			</div>
		</div>
	);
}
