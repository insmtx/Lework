import { type ApiClient, attachmentNote, type PromptSkill } from "@lework/api";

/**
 * 先逐个上传附件，全部成功后再发 prompt；任一步失败都抛出，草稿由调用方保留。
 * 传了 commandName 时改走 OpenCode 命令接口，附件提示成为命令参数。
 */
export async function sendWithAttachments(
	client: ApiClient,
	nodeID: string,
	sessionID: string,
	directory: string,
	text: string,
	idempotencyKey: string,
	files: File[],
	commandName?: string,
	skills?: PromptSkill[],
): Promise<void> {
	const paths: string[] = [];
	for (const file of files) {
		const form = new FormData();
		form.append("file", file);
		const uploaded = await client.uploadFile(nodeID, directory, form);
		paths.push(uploaded.path);
	}
	const body = text + attachmentNote(paths);
	if (commandName) await client.sendCommand(nodeID, sessionID, commandName, body);
	else
		await client.sendPrompt(
			nodeID,
			sessionID,
			body,
			idempotencyKey,
			...(skills?.length ? [skills] : []),
		);
}
