"use client";

import { preserveMarkdownDiagrams, resolveWorkspaceTarget } from "@lework/api";
import { type ReactNode, useMemo, useRef } from "react";
import Markdown, { type Components } from "react-markdown";
import rehypeKatex from "rehype-katex";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import {
	isExternalHttpLink,
	isLocalPreviewLink,
	openExternalLink,
} from "../../utils/open-external-link";
import { CodeBlock } from "./CodeBlock";
import { PlanBlock } from "./PlanBlock";
import { rehypeFileLinks } from "./rehype-file-links";

type MarkdownRendererProps = {
	content: string;
	className?: string;
	onPlanOpen?: (fileId: string) => void;
	onPlanCopy?: (fileId: string) => Promise<void>;
	/** 传入后，回环链接交给桌面端建立隧道；不传时按外链打开。 */
	localPreview?: (url: string) => void;
	/** 传入后，正文里的文件路径可点开；不传时渲染结果与之前一致。 */
	fileLinks?: {
		directory: string;
		onOpen: (path: string) => void;
	};
};

// Parses a single :::plan{...} directive block.
// Format: :::plan{"file_id":"...","summary_lines":N,"total_lines":N}\n<summary>\n:::
const planDirectivePattern = /^:::plan(\{[^}]*\})\s*\n([\s\S]*?)\n:::/gm;

interface PlanDirectiveMeta {
	file_id: string;
	summary_lines: number;
	total_lines: number;
}

function parsePlanMeta(jsonStr: string): PlanDirectiveMeta | null {
	try {
		const parsed = JSON.parse(jsonStr);
		if (
			typeof parsed === "object" &&
			parsed !== null &&
			typeof parsed.file_id === "string" &&
			typeof parsed.summary_lines === "number" &&
			typeof parsed.total_lines === "number"
		) {
			return parsed as PlanDirectiveMeta;
		}
		return null;
	} catch {
		return null;
	}
}

function processContent(content: string): { text: string; planBlocks: PlanDirectiveMeta[] }[] {
	const segments: { text: string; planBlocks: PlanDirectiveMeta[] }[] = [];
	let lastIndex = 0;
	let match: RegExpExecArray | null;

	// Reset lastIndex
	planDirectivePattern.lastIndex = 0;

	match = planDirectivePattern.exec(content);
	while (match !== null) {
		// Push preceding text as a segment
		if (match.index > lastIndex) {
			segments.push({
				text: content.slice(lastIndex, match.index),
				planBlocks: [],
			});
		}

		const meta = parsePlanMeta(match[1] ?? "");
		const summaryContent = match[2] ?? "";
		if (meta) {
			segments.push({
				text: summaryContent,
				planBlocks: [meta],
			});
		} else {
			// Invalid directive — render as plain text.
			segments.push({
				text: match[0],
				planBlocks: [],
			});
		}

		lastIndex = match.index + match[0].length;
		match = planDirectivePattern.exec(content);
	}

	// Push remaining content.
	if (lastIndex < content.length) {
		segments.push({
			text: content.slice(lastIndex),
			planBlocks: [],
		});
	}

	return segments;
}

type MarkdownRenderContext = {
	fileLinks?: MarkdownRendererProps["fileLinks"];
	localPreview?: MarkdownRendererProps["localPreview"];
};

// 组件函数一旦在渲染间换身份，React 会把整个子树卸载重建，表格横向滚动位置也会被清零；
// 通过 ref 读取最新回调，让组件映射本身跨渲染保持稳定。
function buildMarkdownComponents(context: { current: MarkdownRenderContext }): Components {
	return {
		a: ({ href, children, ...props }) => {
			const { fileLinks, localPreview } = context.current;
			const target = fileLinks ? resolveWorkspaceTarget(href ?? "", fileLinks.directory) : null;
			if (fileLinks && target) {
				return (
					<a
						href={href}
						className="lework-file-link"
						onClick={(event) => {
							event.preventDefault();
							fileLinks.onOpen(target);
						}}
						{...props}
					>
						{children}
					</a>
				);
			}

			if (localPreview && isLocalPreviewLink(href)) {
				return (
					<a
						href={href}
						onClick={(event) => {
							event.preventDefault();
							localPreview(href);
						}}
						{...props}
					>
						{children}
					</a>
				);
			}

			if (isExternalHttpLink(href)) {
				return (
					<a
						href={href}
						target="_blank"
						rel="noopener noreferrer"
						onClick={(event) => {
							event.preventDefault();
							openExternalLink(href);
						}}
						{...props}
					>
						{children}
					</a>
				);
			}

			return (
				<a href={href} {...props}>
					{children}
				</a>
			);
		},
		pre: ({ children }) => <CodeBlock>{children}</CodeBlock>,
		table: ({ children }) => (
			<div className="markdown-table-wrap">
				<table>{children}</table>
			</div>
		),
	};
}

export function MarkdownRenderer({
	content,
	className,
	onPlanOpen,
	onPlanCopy,
	fileLinks,
	localPreview,
}: MarkdownRendererProps) {
	const normalizedContent = useMemo(() => preserveMarkdownDiagrams(content), [content]);
	const segments = useMemo(() => processContent(normalizedContent), [normalizedContent]);
	const renderContext = useRef<MarkdownRenderContext>({ fileLinks, localPreview });
	renderContext.current = { fileLinks, localPreview };
	const components = useMemo(() => buildMarkdownComponents(renderContext), []);
	const rehypePlugins = useMemo(
		() =>
			fileLinks
				? [
						rehypeKatex,
						[rehypeFileLinks, { directory: fileLinks.directory }] as [
							typeof rehypeFileLinks,
							{ directory: string },
						],
					]
				: [rehypeKatex],
		[fileLinks],
	);

	if (segments.length === 0) {
		return null;
	}

	// If there are no plan blocks, use the fast path with plain Markdown.
	const hasAnyPlanBlock = segments.some((s) => s.planBlocks.length > 0);
	if (!hasAnyPlanBlock) {
		return (
			<div className={className}>
				<Markdown
					remarkPlugins={[remarkGfm, remarkMath]}
					rehypePlugins={rehypePlugins}
					components={components}
				>
					{normalizedContent}
				</Markdown>
			</div>
		);
	}

	// Render segments with plan blocks interleaved.
	const elements: ReactNode[] = [];
	segments.forEach((seg, i) => {
		if (seg.planBlocks.length > 0) {
			seg.planBlocks.forEach((meta, j) => {
				elements.push(
					<PlanBlock
						key={`plan-${i}-${j}`}
						fileId={meta.file_id}
						onOpen={onPlanOpen}
						onCopy={onPlanCopy}
					>
						<Markdown
							remarkPlugins={[remarkGfm, remarkMath]}
							rehypePlugins={rehypePlugins}
							components={components}
						>
							{seg.text}
						</Markdown>
					</PlanBlock>,
				);
			});
		} else if (seg.text.trim()) {
			elements.push(
				<div key={`text-${i}`}>
					<Markdown
						remarkPlugins={[remarkGfm, remarkMath]}
						rehypePlugins={rehypePlugins}
						components={components}
					>
						{seg.text}
					</Markdown>
				</div>,
			);
		}
	});

	return <div className={className}>{elements}</div>;
}
