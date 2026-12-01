import type { ApiClient } from "@lework/api";

export interface PickedAttachment {
	uri: string;
	name: string;
	mimeType?: string;
	size?: number;
	/** Web 端选择器直接给出 File；原生端只有 uri。 */
	file?: File;
}

/** 打开系统文件选择器；取消时返回空数组，方便调用方直接展开合并。 */
export async function pickAttachments(): Promise<PickedAttachment[]> {
	const DocumentPicker = await import("expo-document-picker");
	const result = await DocumentPicker.getDocumentAsync({
		multiple: true,
		copyToCacheDirectory: true,
	});
	if (result.canceled) return [];
	return result.assets.map((asset) => ({
		uri: asset.uri,
		name: asset.name,
		mimeType: asset.mimeType,
		size: asset.size,
		file: asset.file,
	}));
}

/** 逐个上传附件并返回最终落盘路径；任一失败即抛出，由调用方保留草稿。 */
export async function uploadAttachments(
	client: ApiClient,
	nodeID: string,
	directory: string,
	files: PickedAttachment[],
): Promise<string[]> {
	const paths: string[] = [];
	if (files.length === 0) return paths;
	const { File: LocalFile } = await import("expo-file-system");
	for (const file of files) {
		const form = new FormData();
		if (file.file) {
			form.append("file", file.file, file.name);
		} else {
			// Expo SDK 58 的全局 fetch 不接受 React Native 私有的 { uri } 文件块，
			// 只认 Blob 或带 bytes() 的条目；文件内容仍由 expo-file-system 读取。
			const local = new LocalFile(file.uri);
			form.append(
				"file",
				{
					name: file.name,
					type: file.mimeType ?? "application/octet-stream",
					bytes: () => local.bytes(),
				} as unknown as Blob,
				file.name,
			);
		}
		const uploaded = await client.uploadFile(nodeID, directory, form);
		paths.push(uploaded.path);
	}
	return paths;
}
