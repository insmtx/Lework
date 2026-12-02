"use client";

import { Button } from "@lework/ui/components/ui/button";
import { Textarea } from "@lework/ui/components/ui/textarea";
import { Loader2, ShieldAlert } from "lucide-react";
import { useState } from "react";
import type { PermissionRequest } from "../types";

type PermissionDecision = "once" | "always" | "reject";

interface PermissionCardProps {
	permission: PermissionRequest;
	/** 节点离线时按钮不可点，避免把必然失败的请求发出去。 */
	disabled?: boolean;
	/** dsh 只接受 accept/decline，不提供 always 选项。 */
	allowAlways?: boolean;
	onResolve: (
		permission: PermissionRequest,
		decision: PermissionDecision,
		message?: string,
	) => Promise<void>;
}

export function PermissionCard({
	permission,
	disabled,
	allowAlways = true,
	onResolve,
}: PermissionCardProps) {
	const [busy, setBusy] = useState<PermissionDecision | null>(null);
	const [error, setError] = useState<string | null>(null);
	const [rejecting, setRejecting] = useState(false);
	const [reason, setReason] = useState("");

	const resolve = async (decision: PermissionDecision) => {
		setBusy(decision);
		setError(null);
		try {
			const message = decision === "reject" ? reason.trim() || undefined : undefined;
			await onResolve(permission, decision, message);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法回复审批");
		} finally {
			setBusy(null);
		}
	};

	return (
		<div className="rounded-xl border border-[var(--lework-warning-border)] bg-[var(--lework-warning-soft)] p-3 text-sm shadow-sm">
			<div className="flex items-start gap-2">
				<ShieldAlert className="mt-0.5 size-4 shrink-0 text-[var(--lework-warning)]" />
				<div className="min-w-0 flex-1">
					<div className="font-medium text-[var(--lework-text-strong)]">
						需要审批：<span className="font-mono">{permission.action}</span>
					</div>
					{permission.message ? (
						<p className="mt-1 text-xs text-[var(--lework-text-muted)]">{permission.message}</p>
					) : null}
					{permission.resources?.length ? (
						<div className="mt-2 flex flex-wrap gap-1">
							{permission.resources.slice(0, 6).map((resource) => (
								<code
									key={resource}
									className="max-w-full truncate rounded border border-[var(--lework-warning-border)] bg-[var(--lework-surface)] px-1.5 py-0.5 font-mono text-[11px] text-[var(--lework-warning)]"
								>
									{resource}
								</code>
							))}
						</div>
					) : null}
					{rejecting ? (
						<div className="mt-3 space-y-2">
							<Textarea
								value={reason}
								onChange={(event) => setReason(event.target.value)}
								placeholder="说明拒绝原因（可选）"
								aria-label="拒绝理由（可选）"
								onKeyDown={(event) => {
									if (event.key === "Escape") setRejecting(false);
								}}
								className="min-h-16 text-xs"
								disabled={disabled || busy !== null}
							/>
							<div className="flex flex-wrap gap-2">
								<Button
									size="sm"
									onClick={() => void resolve("reject")}
									disabled={disabled || busy !== null}
								>
									{busy === "reject" ? <Loader2 className="size-3.5 animate-spin" /> : null}
									确认拒绝
								</Button>
								<Button
									size="sm"
									variant="outline"
									onClick={() => setRejecting(false)}
									disabled={busy !== null}
								>
									取消
								</Button>
							</div>
						</div>
					) : (
						<div className="mt-3 flex flex-wrap gap-2">
							<Button
								size="sm"
								onClick={() => void resolve("once")}
								disabled={disabled || busy !== null}
							>
								{busy === "once" ? <Loader2 className="size-3.5 animate-spin" /> : null}
								允许一次
							</Button>
							{allowAlways ? (
								<Button
									size="sm"
									variant="secondary"
									onClick={() => void resolve("always")}
									disabled={disabled || busy !== null}
								>
									{busy === "always" ? <Loader2 className="size-3.5 animate-spin" /> : null}
									总是允许
								</Button>
							) : null}
							<Button
								size="sm"
								variant="outline"
								onClick={() => setRejecting(true)}
								disabled={disabled || busy !== null}
							>
								拒绝
							</Button>
						</div>
					)}
					<p className="mt-2 text-[11px] text-[var(--lework-text-muted)]">
						{allowAlways ? "「总是允许」会保存为项目级规则；" : ""}
						「拒绝」也会拒绝本会话中其他待处理请求。
					</p>
					{error ? <p className="mt-2 text-xs text-destructive">{error}</p> : null}
				</div>
			</div>
		</div>
	);
}
