"use client";

import { Button } from "@lework/ui/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@lework/ui/components/ui/dialog";
import { Input } from "@lework/ui/components/ui/input";
import { useState } from "react";
import { useControlApi } from "../context";

export interface SessionRenameTarget {
	nodeID: string;
	sessionID: string;
	title: string;
}

/** 只在需要时挂载：关闭即卸载，草稿与错误自然丢弃。 */
export function SessionRenameDialog({
	target,
	onClose,
	onSaved,
}: {
	target: SessionRenameTarget;
	onClose: () => void;
	onSaved: () => void;
}): React.ReactElement {
	const { client } = useControlApi();
	const [draft, setDraft] = useState(target.title);
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState<string | null>(null);

	const save = async () => {
		const value = draft.trim();
		if (!value || busy) return;
		setBusy(true);
		setError(null);
		try {
			await client.renameSession(target.nodeID, target.sessionID, value);
			onSaved();
			onClose();
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法重命名会话");
		} finally {
			setBusy(false);
		}
	};

	return (
		<Dialog
			open
			onOpenChange={(open) => {
				// 保存中不接受关闭：卸载后失败结果无处显示，会静默丢掉错误。
				if (!open && !busy) onClose();
			}}
		>
			<DialogContent className="max-w-sm">
				<DialogHeader>
					<DialogTitle>重命名会话</DialogTitle>
				</DialogHeader>
				<Input
					aria-label="会话标题"
					placeholder="会话标题"
					value={draft}
					onChange={(event) => setDraft(event.target.value)}
					onKeyDown={(event) => {
						if (event.key === "Enter") void save();
						if (event.key === "Escape") onClose();
					}}
					disabled={busy}
					autoFocus
				/>
				{error ? (
					<p role="alert" className="text-[11px] font-medium text-destructive">
						{error}
					</p>
				) : null}
				<DialogFooter>
					<Button type="button" variant="outline" onClick={onClose} disabled={busy}>
						取消
					</Button>
					<Button type="button" onClick={() => void save()} disabled={busy || !draft.trim()}>
						保存
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
