"use client";

import { ApiError } from "@lework/api";
import { Button } from "@lework/ui/components/ui/button";
import { Input } from "@lework/ui/components/ui/input";
import { Loader2, LockKeyhole, RefreshCw, ServerCrash } from "lucide-react";
import { type FormEvent, type ReactNode, useCallback, useEffect, useState } from "react";
import { useControlApi } from "../context";
import { ControlServerAddressDialog } from "./control-server-address-dialog";

type GateStatus = "checking" | "authenticated" | "anonymous" | "unreachable" | "offline";

// 探测挂起超过这个时长就按「连不上」处理。丢包或代理挂住连接时 fetch 可能一直
// 不返回，没有超时的话页面会永远停在转圈，连修改服务地址的入口都出不来。
const AUTH_PROBE_TIMEOUT_MS = 8_000;

/**
 * ControlAuthGate 在渲染控制台之前确认控制面会话。
 *
 * 控制面用 HttpOnly Cookie 鉴权，PC 与内嵌页都通过同源 `/api` 访问；远端部署
 * 时浏览器没有控制面会话，页面只会收到一串 401。把「未登录」与「连不上」
 * 分开处理，避免网络故障被误判成登录过期。本机 loopback 直通时 `/api/me`
 * 直接通过，不显示登录框。
 */
export function ControlAuthGate({
	children,
	canEditServerAddress,
	onReload,
}: {
	children: ReactNode;
	canEditServerAddress?: boolean;
	onReload?: () => void;
}) {
	const { client, cache } = useControlApi();
	const [status, setStatus] = useState<GateStatus>("checking");
	const [error, setError] = useState<string | null>(null);
	const [addressDialogOpen, setAddressDialogOpen] = useState(false);

	const check = useCallback(async () => {
		setStatus("checking");
		setError(null);
		let timer: ReturnType<typeof setTimeout> | undefined;
		try {
			// shortcut: 超时只是不再等待，底层 fetch 仍会挂着直到系统超时；要真正取消需给请求层补 AbortSignal。
			await Promise.race([
				client.me(),
				new Promise<never>((_, reject) => {
					timer = setTimeout(() => reject(new Error("连接控制面超时")), AUTH_PROBE_TIMEOUT_MS);
				}),
			]);
			setStatus("authenticated");
		} catch (caught) {
			if (caught instanceof ApiError && caught.status === 401) {
				setStatus("anonymous");
				return;
			}
			// 没有 HTTP 响应（网络失败/超时）且登录过、有缓存时，进入只读离线控制台。
			// 5xx/403 说明服务端有明确答复，不能拿旧数据掩盖故障。
			if (!(caught instanceof ApiError)) {
				const cached = await cache?.hasCache().catch(() => false);
				if (cached) {
					cache?.markOffline();
					setStatus("offline");
					return;
				}
			}
			setStatus("unreachable");
			setError(caught instanceof Error ? caught.message : "无法连接控制面");
		} finally {
			clearTimeout(timer);
		}
	}, [client.me, cache]);

	useEffect(() => {
		void check();
	}, [check]);

	if (status === "authenticated" || status === "offline") return children;

	if (status === "checking") {
		return (
			<div className="flex h-full items-center justify-center gap-2 text-sm text-muted-foreground">
				<Loader2 className="size-4 animate-spin" /> 正在连接控制面…
			</div>
		);
	}

	return (
		<div className="flex h-full items-center justify-center bg-[var(--lework-app-bg)] p-6">
			<div className="w-full max-w-sm rounded-2xl border border-[var(--lework-control-border)] bg-[var(--lework-surface)] p-6 shadow-sm">
				<div className="mb-4 flex size-11 items-center justify-center rounded-2xl bg-[var(--lework-primary-soft)] text-[var(--lework-primary)]">
					{status === "unreachable" ? (
						<ServerCrash className="size-5" />
					) : (
						<LockKeyhole className="size-5" />
					)}
				</div>
				{status === "unreachable" ? (
					<>
						<h1 className="text-lg font-semibold text-[var(--lework-text-strong)]">
							连接不上控制面
						</h1>
						<p className="mt-1 text-sm text-[var(--lework-text-muted)]">
							{error ?? "请确认控制面已启动，或检查反向代理配置。"}
						</p>
						<Button className="mt-4 w-full" variant="outline" onClick={() => void check()}>
							<RefreshCw className="size-4" /> 重试
						</Button>
						{canEditServerAddress === true ? (
							<>
								<Button
									className="mt-2 w-full"
									variant="ghost"
									onClick={() => setAddressDialogOpen(true)}
								>
									修改服务地址
								</Button>
								<ControlServerAddressDialog
									open={addressDialogOpen}
									onOpenChange={setAddressDialogOpen}
									onSaved={onReload}
								/>
							</>
						) : null}
					</>
				) : (
					<LoginForm onAuthenticated={() => setStatus("authenticated")} />
				)}
			</div>
		</div>
	);
}

export function formatAuthError(caught: unknown): string {
	if (caught instanceof ApiError) {
		switch (caught.code) {
			case "email_taken":
				return "该邮箱已注册";
			case "invalid_request":
				return "账号或密码不符合要求（密码至少 8 位）";
			case "registration_closed":
				return "这台服务器未开放注册";
			case "too_many_attempts":
				return "尝试次数过多，请稍后再试";
			default:
				if (caught.status === 401) return "账号或密码错误";
				if (caught.status === 429) return "尝试次数过多，请稍后再试";
				return "操作失败，请稍后重试";
		}
	}
	return caught instanceof Error && caught.message.trim() !== "" ? caught.message : "操作失败，请稍后重试";
}

function LoginForm({ onAuthenticated }: { onAuthenticated: () => void }) {
	const { client } = useControlApi();
	const [mode, setMode] = useState<"login" | "register">("login");
	const [email, setEmail] = useState("");
	const [password, setPassword] = useState("");
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const [canRegister, setCanRegister] = useState(false);

	useEffect(() => {
		let cancelled = false;
		void client
			.getAuthMethods()
			.then((methods) => {
				if (!cancelled) setCanRegister(methods.registration_mode === "open");
			})
			.catch(() => {
				if (!cancelled) setCanRegister(false);
			});
		return () => {
			cancelled = true;
		};
	}, [client.getAuthMethods]);

	const submit = async (event: FormEvent<HTMLFormElement>) => {
		event.preventDefault();
		setBusy(true);
		setError(null);
		try {
			const normalizedEmail = email.trim();
			if (mode === "register") await client.register(normalizedEmail, password);
			else await client.login(normalizedEmail, password);
			onAuthenticated();
		} catch (caught) {
			setError(formatAuthError(caught));
		} finally {
			setBusy(false);
		}
	};

	return (
		<form onSubmit={(event) => void submit(event)} className="space-y-3">
			<h1 className="text-lg font-semibold text-[var(--lework-text-strong)]">
				{mode === "register" ? "注册账号" : "登录控制面"}
			</h1>
			<p className="text-sm text-[var(--lework-text-muted)]">
				项目、节点与审批都来自控制面，需要使用控制面账号登录。
			</p>
			<label className="block space-y-1.5" htmlFor="control-plane-email">
				<span className="text-xs font-medium text-[var(--lework-text)]">邮箱</span>
				<Input
					id="control-plane-email"
					type="text"
					autoComplete="username"
					value={email}
					onChange={(event) => setEmail(event.target.value)}
					placeholder="admin"
					disabled={busy}
					autoFocus
				/>
			</label>
			<label className="block space-y-1.5" htmlFor="control-plane-password">
				<span className="text-xs font-medium text-[var(--lework-text)]">密码</span>
				<Input
					id="control-plane-password"
					type="password"
					autoComplete={mode === "register" ? "new-password" : "current-password"}
					value={password}
					onChange={(event) => setPassword(event.target.value)}
					disabled={busy}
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
			<Button type="submit" className="w-full" disabled={busy || !email.trim() || !password}>
				{busy ? <Loader2 className="size-4 animate-spin" /> : null}
				{busy ? "正在提交" : mode === "register" ? "注册并登录" : "登录"}
			</Button>
			{canRegister ? (
				<Button
					type="button"
					variant="ghost"
					className="w-full"
					disabled={busy}
					onClick={() => {
						setError(null);
						setMode((current) => (current === "login" ? "register" : "login"));
					}}
				>
					{mode === "register" ? "已有账号，去登录" : "还没有账号？注册"}
				</Button>
			) : null}
		</form>
	);
}
