"use client";

import type { Catalog } from "@lework/api";
import { Popover, PopoverContent, PopoverTrigger } from "@lework/ui/components/ui/popover";
import { cn } from "@lework/ui/lib/utils";
import { ArrowLeft, ChevronRight, Slash } from "lucide-react";
import { useState } from "react";

interface SkillCommandPickerProps {
	catalog?: Catalog;
	loading?: boolean;
	disabled?: boolean;
	onPickCommand: (name: string) => void;
	onPickSkill: (id: string) => void;
}

const ITEM_CLASS =
	"flex w-full items-start gap-2 rounded-md px-2 py-1.5 text-left transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";

/**
 * SkillCommandPicker 是输入框旁的技能/命令入口。
 *
 * 一级直接列技能，命令收进第一项，避免技能多时命令被挤到看不见；
 * 选中即回调并关闭，不做二次确认。
 */
export function SkillCommandPicker({
	catalog,
	loading,
	disabled,
	onPickCommand,
	onPickSkill,
}: SkillCommandPickerProps) {
	const [open, setOpen] = useState(false);
	const [mode, setMode] = useState<"root" | "commands">("root");
	const [filter, setFilter] = useState("");

	if (!catalog || (catalog.skills.length === 0 && catalog.commands.length === 0)) return null;

	const keyword = filter.trim().toLowerCase();
	const matches = (text: string) => keyword === "" || text.toLowerCase().includes(keyword);
	const skills = catalog.skills.filter((skill) =>
		matches(`${skill.id} ${skill.name} ${skill.description}`),
	);
	const commands = catalog.commands.filter((command) =>
		matches(`${command.name} ${command.description}`),
	);

	const pickSkill = (id: string) => {
		setOpen(false);
		onPickSkill(id);
	};
	const pickCommand = (name: string) => {
		setOpen(false);
		onPickCommand(name);
	};

	return (
		<Popover
			open={open}
			onOpenChange={(next) => {
				setOpen(next);
				if (!next) {
					setMode("root");
					setFilter("");
				}
			}}
		>
			<PopoverTrigger
				type="button"
				aria-label="选择技能或命令"
				disabled={disabled}
				className={cn(
					"inline-flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground",
					"disabled:pointer-events-none disabled:opacity-50",
				)}
			>
				<Slash className="size-4" />
			</PopoverTrigger>
			<PopoverContent align="start" sideOffset={6} className="w-72 p-2">
				<input
					value={filter}
					onChange={(event) => setFilter(event.target.value)}
					placeholder={mode === "root" ? "搜索技能或命令" : "搜索命令"}
					aria-label="搜索技能或命令"
					className="mb-1 w-full rounded-md border border-input bg-transparent px-2 py-1 text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring"
				/>
				{mode === "root" ? (
					<div className="max-h-72 overflow-y-auto">
						<button type="button" className={ITEM_CLASS} onClick={() => setMode("commands")}>
							<span className="text-sm">命令</span>
							<ChevronRight className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
							{loading ? (
								<span className="ml-auto text-[11px] text-muted-foreground">加载中…</span>
							) : null}
						</button>
						{skills.map((skill) => (
							<button
								key={skill.id}
								type="button"
								className={ITEM_CLASS}
								onClick={() => pickSkill(skill.id)}
							>
								<span className="font-mono text-xs">@{skill.id}</span>
								{skill.description ? (
									<span className="truncate text-[11px] text-muted-foreground">
										{skill.description}
									</span>
								) : null}
							</button>
						))}
						{skills.length === 0 && !loading ? (
							<p className="px-2 py-2 text-[11px] text-muted-foreground">没有匹配的技能</p>
						) : null}
					</div>
				) : (
					<div className="max-h-72 overflow-y-auto">
						<button
							type="button"
							className={cn(ITEM_CLASS, "text-muted-foreground")}
							onClick={() => setMode("root")}
						>
							<ArrowLeft className="mt-0.5 size-3.5 shrink-0" />
							<span className="text-xs">技能</span>
						</button>
						{commands.map((command) => (
							<button
								key={command.name}
								type="button"
								className={ITEM_CLASS}
								onClick={() => pickCommand(command.name)}
							>
								<span className="font-mono text-xs">/{command.name}</span>
								{command.description ? (
									<span className="truncate text-[11px] text-muted-foreground">
										{command.description}
									</span>
								) : null}
							</button>
						))}
						{commands.length === 0 ? (
							<p className="px-2 py-2 text-[11px] text-muted-foreground">没有匹配的命令</p>
						) : null}
					</div>
				)}
			</PopoverContent>
		</Popover>
	);
}
