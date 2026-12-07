import {
	type ApiClient,
	attachmentNote,
	type ModelRef,
	type PromptSkill,
	type Session,
} from "@lework/api";
import type { Engine } from "../engines";

export interface CreateAndSendInput {
	nodeID: string;
	directory: string;
	text: string;
	files: File[];
	idempotencyKey: string;
	engine?: Engine;
	commandName?: string;
	model?: ModelRef;
	skills?: PromptSkill[];
}

/**
 * createSessionAndSend 新建会话并发送首条 prompt。
 *
 * 必须先上传再建会话：附件落到项目根目录，prompt 里的提示才能引用到它们；
 * 上传失败时直接抛出，避免留下一个空会话。
 */
export async function createSessionAndSend(
	client: ApiClient,
	input: CreateAndSendInput,
): Promise<Session> {
	const paths: string[] = [];
	for (const file of input.files) {
		const form = new FormData();
		form.append("file", file);
		const uploaded = await client.uploadFile(input.nodeID, input.directory, form);
		paths.push(uploaded.path);
	}
	const session = input.model
		? await client.createSession(input.nodeID, input.directory, input.engine, input.model)
		: await client.createSession(input.nodeID, input.directory, input.engine);
	const body = input.text + attachmentNote(paths);
	if (input.commandName) {
		await client.sendCommand(input.nodeID, session.id, input.commandName, body);
	} else {
		await client.sendPrompt(
			input.nodeID,
			session.id,
			body,
			input.idempotencyKey,
			...(input.skills?.length ? [input.skills] : []),
		);
	}
	return session;
}
