"use client";

import type { ModelCatalog, ModelOption, ModelRef } from "@lework/api";
import { Popover, PopoverContent, PopoverTrigger } from "@lework/ui/components/ui/popover";
import { cn } from "@lework/ui/lib/utils";
import { Check, ChevronDown, Loader2 } from "lucide-react";
import { useEffect, useState } from "react";
import { useControlApi } from "../context";
import type { Engine } from "../engines";
import { groupModels, isCurrentModel } from "../models";

interface ModelPickerProps {
	nodeID: string;
	engine: Engine;
	directory: string;
	value: ModelRef | null;
	disabled?: boolean;
	onSelect: (model: ModelOption) => void;
}

/**
 * ModelPicker 是模型选择入口：打开时才实时读节点引擎配置。
 *
 * 选中即触发 onSelect 并关闭；读取失败或列表为空都在弹层内展示，
 * 不阻断输入框发送。
 */
export function ModelPicker({
	nodeID,
	engine,
	directory,
	value,
	disabled,
	onSelect,
}: ModelPickerProps) {
	const { client } = useControlApi();
	const [open, setOpen] = useState(false);
	const [catalog, setCatalog] = useState<ModelCatalog | null>(null);
	const [loading, setLoading] = useState(false);
	const [error, setError] = useState<string | null>(null);

	useEffect(() => {
		if (!open) return;
		let cancelled = false;
		setLoading(true);
		setError(null);
		setCatalog(null);
		client
			.listNodeModels(nodeID, engine, directory)
			.then((result) => {
				if (!cancelled) setCatalog(result);
			})
			.catch((caught: unknown) => {
				if (!cancelled) {
					setError(caught instanceof Error ? caught.message : "模型列表读取失败");
				}
			})
			.finally(() => {
				if (!cancelled) setLoading(false);
			});
		return () => {
			cancelled = true;
		};
	}, [open, client, nodeID, engine, directory]);

	const current = catalog?.models.find((option) => isCurrentModel(option, value)) ?? null;
	const label = value ? (current?.name ?? value.id) : "默认";
	const groups = catalog ? groupModels(catalog) : [];

	const pick = (model: ModelOption) => {
		setOpen(false);
		onSelect(model);
	};

	return (
		<Popover open={open} onOpenChange={setOpen}>
			<PopoverTrigger
				type="button"
				disabled={disabled}
				className={cn(
					"flex h-8 shrink-0 items-center gap-1.5 rounded-md border px-2.5 text-xs transition-colors",
					"border-input bg-background text-foreground hover:bg-muted",
					disabled && "cursor-not-allowed opacity-50",
				)}
			>
				<span className="text-[11px] text-muted-foreground">模型</span>
				<span className="max-w-32 truncate font-medium">{label}</span>
				<ChevronDown className="size-3.5 text-muted-foreground" />
			</PopoverTrigger>
			<PopoverContent align="end" sideOffset={4} className="w-64 p-0">
				<div className="max-h-80 overflow-y-auto p-1">
					{loading ? (
						<p className="flex items-center gap-2 px-2 py-3 text-xs text-muted-foreground">
							<Loader2 className="size-3.5 animate-spin" /> 正在读取模型列表…
						</p>
					) : error ? (
						<p role="alert" className="px-2 py-3 text-xs text-destructive">
							{error}
						</p>
					) : groups.length === 0 ? (
						<p className="px-2 py-3 text-xs text-muted-foreground">该引擎没有可用模型</p>
					) : (
						groups.map((group) => (
							<div key={group.group} className="py-1">
								<div className="px-2 py-1 text-[10px] font-medium uppercase tracking-wider text-muted-foreground">
									{group.group}
								</div>
								{group.models.map((model) => {
									const selected = isCurrentModel(model, value);
									const isDefault = catalog?.default
										? isCurrentModel(model, catalog.default)
										: false;
									return (
										<button
											key={`${model.providerID ?? ""}:${model.id}`}
											type="button"
											onClick={() => pick(model)}
											className={cn(
												"flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs transition-colors hover:bg-muted",
												selected && "bg-muted",
											)}
										>
											<span className="min-w-0 flex-1 truncate">{model.name || model.id}</span>
											{isDefault ? (
												<span className="shrink-0 text-[10px] text-muted-foreground">默认</span>
											) : null}
											{selected ? <Check className="size-3.5 shrink-0" /> : null}
										</button>
									);
								})}
							</div>
						))
					)}
				</div>
				{engine === "codex" || engine === "pi" ? (
					<p className="border-t px-3 py-2 text-[11px] text-muted-foreground">下一轮生效</p>
				) : null}
			</PopoverContent>
		</Popover>
	);
}
