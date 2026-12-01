"use client";

import { readServerAddress, saveServerBaseURL, testServerConnection } from "@lework/store";
import { Button } from "@lework/ui/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@lework/ui/components/ui/dialog";
import { Input } from "@lework/ui/components/ui/input";
import { Loader2, Server } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";

/**
 * ControlServerAddressDialog 让用户在控制面连不上时改服务地址。
 *
 * 地址存在 @lework/store 里，桌面端由主进程反代到新地址；保存后必须整页重新
 * 加载，模块级的 `API_BASE_URL` 才会生效。
 */
export function ControlServerAddressDialog({
	open,
	onOpenChange,
	onSaved,
}: {
	open: boolean;
	onOpenChange: (open: boolean) => void;
	onSaved?: () => void;
}) {
	const [serverURL, setServerURL] = useState("");
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const [currentURL, setCurrentURL] = useState<string | null>(null);
	const [canSaveAnyway, setCanSaveAnyway] = useState(false);

	// 每次重新打开都从空白开始：上次失败的地址和错误不该留在输入框里。
	useEffect(() => {
		if (!open) return;
		setServerURL("");
		setError(null);
		setCanSaveAnyway(false);
		let cancelled = false;
		// 连不上时用户最需要知道「当前连的是哪」，地址可能来自桌面主进程而不是 localStorage。
		void readServerAddress().then((url) => {
			if (!cancelled) setCurrentURL(url);
		});
		return () => {
			cancelled = true;
		};
	}, [open]);

	const persist = (value: string) => {
		saveServerBaseURL(value);
		onOpenChange(false);
		if (onSaved) onSaved();
		else window.location.reload();
	};

	const submit = async (event: FormEvent<HTMLFormElement>) => {
		event.preventDefault();
		setBusy(true);
		setError(null);
		try {
			const normalized = await testServerConnection(serverURL);
			persist(normalized);
		} catch (caught) {
			// store 已经把网络/格式错误翻译成中文，直接展示。
			setError(caught instanceof Error ? caught.message : "无法连接后端服务");
			setCanSaveAnyway(true);
		} finally {
			setBusy(false);
		}
	};

	// 测试失败不锁死配置：网络问题或服务暂时不可达时，仍要能让用户先换一个地址。
	const saveAnyway = () => {
		setError(null);
		try {
			persist(serverURL);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法保存服务地址");
		}
	};

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="max-w-sm">
				<form onSubmit={(event) => void submit(event)} className="space-y-4">
					<DialogHeader>
						<DialogTitle>修改服务地址</DialogTitle>
						<DialogDescription>
							填写控制面地址，测试通过后保存并重新加载。
							{currentURL ? (
								<span className="mt-1 block break-all font-mono text-xs text-muted-foreground">
									当前地址：{currentURL.replace(/\/v1$/, "")}
								</span>
							) : null}
						</DialogDescription>
					</DialogHeader>
					<label className="block space-y-1.5" htmlFor="control-server-address">
						<span className="text-xs font-medium text-[var(--lework-text)]">服务地址</span>
						<Input
							id="control-server-address"
							type="url"
							value={serverURL}
							onChange={(event) => {
								setServerURL(event.target.value);
								setError(null);
								setCanSaveAnyway(false);
							}}
							placeholder="https://control.example.com"
							disabled={busy}
							autoFocus
						/>
					</label>
					{error ? (
						<p
							className="rounded-lg border border-[var(--lework-danger-border)] bg-[var(--lework-danger-soft)] px-3 py-2 text-xs text-[var(--lework-danger)]"
							role="alert"
						>
							{error}
						</p>
					) : null}
					<DialogFooter>
						{canSaveAnyway ? (
							<Button
								type="button"
								variant="outline"
								onClick={saveAnyway}
								disabled={busy || !serverURL.trim()}
							>
								仍然保存
							</Button>
						) : null}
						<Button type="submit" disabled={busy || !serverURL.trim()}>
							{busy ? <Loader2 className="size-4 animate-spin" /> : <Server className="size-4" />}
							{busy ? "正在测试连接" : "测试并保存"}
						</Button>
					</DialogFooter>
				</form>
			</DialogContent>
		</Dialog>
	);
}
