"use client";

import {
	DEFAULT_SPEECH_SETTINGS,
	normalizeSpeechRate,
	SPEECH_RATES,
	type SpeechSettings,
} from "@lework/api";
import {
	isPrivateDeployment,
	readServerAddress,
	readStoredSpeechRate,
	readStoredSpeechVoice,
	writeStoredSpeechRate,
	writeStoredSpeechVoice,
} from "@lework/store";
import { Button } from "@lework/ui/components/ui/button";
import { Input } from "@lework/ui/components/ui/input";
import { Switch } from "@lework/ui/components/ui/switch";
import { Download, Loader2, RefreshCcw, Server } from "lucide-react";
import { type FormEvent, useEffect, useState } from "react";
import { ControlServerAddressDialog } from "../../components/control-server-address-dialog";
import {
	clearDesktopLocalNodeIdentity,
	DesktopModeSettings,
} from "../../components/desktop-mode-settings";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";
import { useDisplayPreferences } from "../../display-preferences";
import {
	isNotificationEnabled,
	setNotificationEnabled,
	supportsNotifications,
} from "../../notifications";
import { listSpeechVoices, type SpeechVoice, subscribeSpeechVoices } from "../../speech-voices";
import { useThemeMode } from "../../theme/theme-context";
import { setCurrentSpeechSettings } from "../../use-speech";

type Status = "checking" | "connected" | "failed" | "offline";

const SPEECH_RATE_LABELS: Record<number, string> = {
	0.75: "慢",
	1: "标准",
	1.25: "较快",
	1.5: "快",
};

type DesktopUpdatePhase =
	| "idle"
	| "checking"
	| "available"
	| "downloading"
	| "downloaded"
	| "up-to-date"
	| "error"
	| "unsupported";

type DesktopUpdateState = {
	currentVersion: string;
	phase: DesktopUpdatePhase;
	message: string;
	availableVersion?: string;
	downloadedVersion?: string;
	downloadUrl?: string;
	progressPercent?: number;
	canCheck: boolean;
	canRestart: boolean;
};

type DesktopUpdates = {
	getState: () => Promise<DesktopUpdateState>;
	checkForUpdates: () => Promise<DesktopUpdateState>;
	quitAndInstall: () => Promise<boolean>;
	openExternal: (url: string) => Promise<boolean>;
	subscribe: (listener: (state: DesktopUpdateState) => void) => () => void;
};

// control-ui 同时跑在 Web 和 Electron 里，只有桌面构建注入了这个桥。
function getDesktopUpdates(): DesktopUpdates | null {
	if (typeof window === "undefined") return null;
	return (window as Window & { leworkDesktop?: DesktopUpdates }).leworkDesktop ?? null;
}

/**
 * ControlSettingsView 是 Web 与桌面共用的设置页：账号、服务地址与连接状态。
 *
 * 地址存在 @lework/store；桌面端由主进程把 /v1 与 /api 反代到同一台控制面，
 * 改完必须整页 reload，模块级的 API_BASE_URL 才会重新求值。
 */
export function ControlSettingsView({
	editableAddress,
	onReload,
}: {
	editableAddress?: boolean;
	onReload?: () => void;
}) {
	const { client, cache } = useControlApi();
	const { prefs: displayPrefs, setPrefs: setDisplayPrefs } = useDisplayPreferences();
	const theme = useThemeMode();
	const [account, setAccount] = useState("未登录");
	const [serverAddress, setServerAddress] = useState<string | null>(null);
	const [status, setStatus] = useState<Status>("checking");
	const [addressDialogOpen, setAddressDialogOpen] = useState(false);
	const [speech, setSpeech] = useState<SpeechSettings>(DEFAULT_SPEECH_SETTINGS);
	const [voices, setVoices] = useState<SpeechVoice[]>([]);
	const [notifySupported, setNotifySupported] = useState(false);
	const [notifyEnabled, setNotifyEnabled] = useState(false);
	const [passwords, setPasswords] = useState({ current: "", next: "", confirm: "" });
	const [passwordBusy, setPasswordBusy] = useState(false);
	const [passwordStatus, setPasswordStatus] = useState<{ ok: boolean; text: string } | null>(null);

	// 朗读偏好也只在客户端读，理由同下面的地址：SSR 时不存在 localStorage。
	useEffect(() => {
		const stored: SpeechSettings = {
			voiceID: readStoredSpeechVoice(),
			rate: normalizeSpeechRate(readStoredSpeechRate()),
		};
		setSpeech(stored);
		setCurrentSpeechSettings(stored);
	}, []);

	useEffect(() => {
		setVoices(listSpeechVoices());
		setNotifySupported(supportsNotifications());
		setNotifyEnabled(isNotificationEnabled());
		return subscribeSpeechVoices(() => setVoices(listSpeechVoices()));
	}, []);

	const updateNotifications = async (next: boolean) => {
		// 首次开启时顺手请求权限，用户拒绝也不影响开关本身。
		if (next && Notification.permission === "default") {
			await Notification.requestPermission();
		}
		setNotificationEnabled(next);
		setNotifyEnabled(next);
	};

	const updateSpeech = (next: SpeechSettings) => {
		setSpeech(next);
		setCurrentSpeechSettings(next);
		writeStoredSpeechVoice(next.voiceID);
		writeStoredSpeechRate(next.rate);
	};

	// 只在挂载时探测一次，顺便在客户端读地址，避免 SSR 与 localStorage 不一致。
	useEffect(() => {
		let cancelled = false;
		void readServerAddress().then((address) => {
			if (!cancelled) setServerAddress(address);
		});
		void client.me().then(
			(me) => {
				if (cancelled) return;
				setAccount(me.user?.email ?? "本机管理员");
				setStatus("connected");
			},
			() => {
				if (cancelled) return;
				// 离线时 me() 必然失败，但会话还在；显示「未登录」会误导用户去退出登录，
				// 退出会清掉缓存。
				const offlineNow = cache?.getStatus().offline ?? false;
				setAccount(offlineNow ? "离线（账号信息不可用）" : "未登录");
				setStatus(offlineNow ? "offline" : "failed");
			},
		);
		return () => {
			cancelled = true;
		};
	}, [client, cache]);

	const submitPassword = async (event: FormEvent) => {
		event.preventDefault();
		if (passwords.next.length < 8) {
			setPasswordStatus({ ok: false, text: "新密码至少 8 位。" });
			return;
		}
		if (passwords.next !== passwords.confirm) {
			setPasswordStatus({ ok: false, text: "两次输入的新密码不一致。" });
			return;
		}
		setPasswordBusy(true);
		setPasswordStatus(null);
		try {
			await client.changePassword(passwords.current, passwords.next);
			setPasswords({ current: "", next: "", confirm: "" });
			setPasswordStatus({ ok: true, text: "密码已更新，其他设备需要重新登录。" });
		} catch (caught) {
			setPasswordStatus({
				ok: false,
				text: caught instanceof Error ? caught.message : "修改密码失败",
			});
		} finally {
			setPasswordBusy(false);
		}
	};

	const logout = async () => {
		try {
			await client.logout();
		} catch {
			// 会话可能已过期；退出后仍要刷新回登录态。
		}
		await clearDesktopLocalNodeIdentity();
		if (onReload) onReload();
		else window.location.reload();
	};

	return (
		<div className="lework-page">
			<PageHeader
				icon={<Server className="size-4" />}
				title="设置"
				description="查看当前账号、服务地址与连接状态。"
			/>

			<div className="lework-page-body">
				<section className="lework-card max-w-2xl space-y-5 p-5">
					<div className="flex items-start justify-between gap-4">
						<div className="min-w-0">
							<p className="text-xs text-[var(--lework-text-muted)]">账号</p>
							<p className="mt-1 truncate text-sm font-medium text-[var(--lework-text-strong)]">
								{account}
							</p>
						</div>
						<Button variant="outline" size="sm" onClick={() => void logout()}>
							退出登录
						</Button>
					</div>

					<div className="min-w-0">
						<p className="text-xs text-[var(--lework-text-muted)]">服务地址</p>
						<p className="mt-1 break-all font-mono text-sm text-[var(--lework-text)]">
							{serverAddress ?? "由部署/主进程配置决定"}
						</p>
					</div>

					<div className="flex items-start justify-between gap-4">
						<div>
							<p className="text-xs text-[var(--lework-text-muted)]">连接状态</p>
							<p className="mt-1 flex items-center gap-1.5 text-sm text-[var(--lework-text-strong)]">
								{status === "checking" ? (
									<>
										<Loader2 className="size-3.5 animate-spin" /> 正在连接
									</>
								) : status === "connected" ? (
									"已连接"
								) : status === "offline" ? (
									"当前离线"
								) : (
									"连接失败"
								)}
							</p>
						</div>
						{editableAddress === true ? (
							<Button variant="outline" size="sm" onClick={() => setAddressDialogOpen(true)}>
								修改服务地址
							</Button>
						) : null}
					</div>
				</section>

				<DesktopModeSettings onReload={onReload} />

				{status === "connected" ? (
					<section className="lework-card max-w-2xl space-y-3 p-5">
						<div>
							<h2 className="lework-card-title">修改密码</h2>
							<p className="mt-1 lework-text-caption">
								修改后其他设备会退出登录，当前会话保持有效。
							</p>
						</div>
						<form className="space-y-3" onSubmit={submitPassword}>
							<div className="block space-y-1 text-sm">
								<span className="text-[var(--lework-text-muted)]">当前密码</span>
								<Input
									aria-label="当前密码"
									type="password"
									autoComplete="current-password"
									value={passwords.current}
									onChange={(event) =>
										setPasswords((prev) => ({ ...prev, current: event.target.value }))
									}
									disabled={passwordBusy}
								/>
							</div>
							<div className="block space-y-1 text-sm">
								<span className="text-[var(--lework-text-muted)]">新密码</span>
								<Input
									aria-label="新密码"
									type="password"
									autoComplete="new-password"
									value={passwords.next}
									onChange={(event) =>
										setPasswords((prev) => ({ ...prev, next: event.target.value }))
									}
									disabled={passwordBusy}
								/>
							</div>
							<div className="block space-y-1 text-sm">
								<span className="text-[var(--lework-text-muted)]">确认新密码</span>
								<Input
									aria-label="确认新密码"
									type="password"
									autoComplete="new-password"
									value={passwords.confirm}
									onChange={(event) =>
										setPasswords((prev) => ({ ...prev, confirm: event.target.value }))
									}
									disabled={passwordBusy}
								/>
							</div>
							{passwordStatus ? (
								<p
									className={
										passwordStatus.ok
											? "text-xs text-[var(--lework-success)]"
											: "text-xs text-[var(--lework-danger)]"
									}
								>
									{passwordStatus.text}
								</p>
							) : null}
							<Button type="submit" size="sm" disabled={passwordBusy}>
								{passwordBusy ? <Loader2 className="size-3.5 animate-spin" /> : null}
								更新密码
							</Button>
						</form>
					</section>
				) : null}

				<section className="lework-card max-w-2xl space-y-4 p-5">
					<div>
						<h2 className="lework-card-title">显示</h2>
						<p className="mt-1 lework-text-caption">只影响这台设备的展示，不改变会话内容。</p>
					</div>
					{(
						[
							{
								label: "思考过程",
								value: displayPrefs.processDisplay,
								options: [
									["hidden", "隐藏"],
									["brief", "摘要"],
									["full", "完整"],
								],
								set: (value: string) =>
									setDisplayPrefs({
										...displayPrefs,
										processDisplay: value as typeof displayPrefs.processDisplay,
									}),
							},
							{
								label: "工具详情",
								value: displayPrefs.toolDisplay,
								options: [
									["hidden", "隐藏"],
									["collapsed", "折叠"],
									["expanded", "展开"],
								],
								set: (value: string) =>
									setDisplayPrefs({
										...displayPrefs,
										toolDisplay: value as typeof displayPrefs.toolDisplay,
									}),
							},
							{
								label: "字号",
								value: displayPrefs.fontSize,
								options: [
									["small", "小"],
									["standard", "标准"],
									["large", "大"],
								],
								set: (value: string) =>
									setDisplayPrefs({
										...displayPrefs,
										fontSize: value as typeof displayPrefs.fontSize,
									}),
							},
						] as const
					).map((group) => (
						<fieldset
							key={group.label}
							className="m-0 flex flex-wrap items-center gap-2 border-0 p-0"
						>
							<legend className="mr-2 text-xs text-[var(--lework-text-muted)]">
								{group.label}
							</legend>
							{group.options.map(([value, label]) => (
								<Button
									key={value}
									type="button"
									size="sm"
									variant={group.value === value ? "default" : "outline"}
									aria-pressed={group.value === value}
									onClick={() => group.set(value)}
								>
									{label}
								</Button>
							))}
						</fieldset>
					))}
				</section>

				{theme ? (
					<section className="lework-card max-w-2xl space-y-3 p-5">
						<div>
							<h2 className="lework-card-title">外观</h2>
							<p className="mt-1 lework-text-caption">跟随系统，或固定亮色 / 暗色。</p>
						</div>
						<fieldset className="m-0 flex flex-wrap gap-2 border-0 p-0" aria-label="外观">
							{(
								[
									["system", "跟随系统"],
									["light", "亮色"],
									["dark", "暗色"],
								] as const
							).map(([value, label]) => (
								<Button
									key={value}
									type="button"
									size="sm"
									variant={theme.mode === value ? "default" : "outline"}
									aria-pressed={theme.mode === value}
									onClick={() => theme.setMode(value)}
								>
									{label}
								</Button>
							))}
						</fieldset>
					</section>
				) : null}

				<section className="lework-card max-w-2xl space-y-3 p-5">
					<div>
						<h2 className="lework-card-title">语音</h2>
						<p className="mt-1 lework-text-caption">
							用系统提供的语音朗读回复与文件；音色与语速对下一次朗读生效。
						</p>
					</div>
					<label className="flex items-center gap-3 text-sm">
						<span className="text-[var(--lework-text-muted)]">音色</span>
						<select
							aria-label="音色"
							className="h-8 min-w-0 flex-1 rounded-md border bg-card px-2 text-sm"
							value={speech.voiceID ?? ""}
							onChange={(event) => updateSpeech({ ...speech, voiceID: event.target.value || null })}
						>
							<option value="">系统默认</option>
							{voices.map((voice) => (
								<option key={voice.id} value={voice.id}>
									{voice.name}（{voice.language}）
								</option>
							))}
						</select>
					</label>
					<fieldset className="m-0 flex flex-wrap gap-2 border-0 p-0" aria-label="语速">
						{SPEECH_RATES.map((rate) => (
							<Button
								key={rate}
								type="button"
								size="sm"
								variant={speech.rate === rate ? "default" : "outline"}
								aria-pressed={speech.rate === rate}
								onClick={() => updateSpeech({ ...speech, rate })}
							>
								{SPEECH_RATE_LABELS[rate] ?? "标准"}
							</Button>
						))}
					</fieldset>
					{voices.length === 0 ? (
						<p className="text-xs text-[var(--lework-text-muted)]">
							当前系统没有可用的本地语音，朗读会退回默认语音。
						</p>
					) : null}
				</section>

				{notifySupported ? (
					<section className="lework-card max-w-2xl space-y-3 p-5">
						<div>
							<h2 className="lework-card-title">通知</h2>
							<p className="mt-1 lework-text-caption">
								页面在后台时，用系统通知提醒任务完成，并在标题上显示未读数量。
							</p>
						</div>
						<div className="flex items-center justify-between gap-3 text-sm">
							<span>执行完成时通知</span>
							<Switch
								aria-label="执行完成时通知"
								checked={notifyEnabled}
								onCheckedChange={(checked) => void updateNotifications(checked)}
							/>
						</div>
					</section>
				) : null}

				<DesktopUpdateSection />
			</div>

			{editableAddress === true ? (
				<ControlServerAddressDialog
					open={addressDialogOpen}
					onOpenChange={setAddressDialogOpen}
					onSaved={onReload}
				/>
			) : null}
		</div>
	);
}

function DesktopUpdateSection() {
	const bridge = getDesktopUpdates();
	const [state, setState] = useState<DesktopUpdateState | null>(null);
	const [loadFailed, setLoadFailed] = useState(false);
	const [busy, setBusy] = useState(false);

	useEffect(() => {
		if (!bridge) return;
		let active = true;
		void bridge.getState().then(
			(next) => {
				if (active) setState(next);
			},
			() => {
				if (active) setLoadFailed(true);
			},
		);
		const unsubscribe = bridge.subscribe((next) => setState(next));
		return () => {
			active = false;
			unsubscribe();
		};
	}, [bridge]);

	if (!bridge || isPrivateDeployment) return null;

	const check = async () => {
		setBusy(true);
		try {
			setState(await bridge.checkForUpdates());
			setLoadFailed(false);
		} catch {
			setState((prev) =>
				prev ? { ...prev, phase: "error", message: "检查更新失败，请稍后重试" } : prev,
			);
		} finally {
			setBusy(false);
		}
	};

	const checking = busy || state?.phase === "checking";
	const downloading = state?.phase === "downloading";
	const downloadUrl = state?.downloadUrl;
	const message = loadFailed
		? "读取更新状态失败，请手动检查"
		: state?.phase === "up-to-date"
			? "当前已是最新版本"
			: state?.message || "尚未检查更新";

	return (
		<section className="lework-card max-w-2xl space-y-4 p-5">
			<div className="flex items-start justify-between gap-4">
				<div className="min-w-0">
					<p className="text-xs text-[var(--lework-text-muted)]">应用版本</p>
					<p className="mt-1 text-sm font-medium text-[var(--lework-text-strong)]">
						v{state?.currentVersion ?? "0.0.0"}
					</p>
					<p className="mt-1 text-xs text-[var(--lework-text-muted)]">{message}</p>
				</div>
				<div className="flex shrink-0 items-center gap-2">
					{state?.phase === "available" && downloadUrl ? (
						<Button
							variant="outline"
							size="sm"
							onClick={() => void bridge.openExternal(downloadUrl)}
						>
							<Download className="size-3.5" />
							下载安装包
						</Button>
					) : null}
					{state?.phase === "downloaded" ? (
						<Button size="sm" onClick={() => void bridge.quitAndInstall()}>
							重启并安装
						</Button>
					) : null}
					<Button
						variant="outline"
						size="sm"
						onClick={() => void check()}
						disabled={(state !== null && state.canCheck !== true) || checking || downloading}
					>
						{checking ? (
							<Loader2 className="size-3.5 animate-spin" />
						) : (
							<RefreshCcw className="size-3.5" />
						)}
						检查更新
					</Button>
				</div>
			</div>
			{downloading && typeof state?.progressPercent === "number" ? (
				<div className="h-1.5 overflow-hidden rounded-full bg-[var(--lework-surface-soft)]">
					<div
						className="h-full rounded-full bg-[var(--lework-primary)]"
						style={{ width: `${Math.max(0, Math.min(state.progressPercent, 100))}%` }}
					/>
				</div>
			) : null}
		</section>
	);
}
