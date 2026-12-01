import { normalizeSpeechRate, SPEECH_RATES } from "@lework/api";
import { Pressable, StyleSheet, Text } from "react-native";

import {
	createSettingsStyles,
	Segmented,
	SettingsPage,
	SettingsSection,
} from "../../src/settings/components";
import { useSpeechVoices } from "../../src/speech/use-speech-voices";
import type { Theme } from "../../src/theme/theme";
import { useThemePreference } from "../../src/theme/theme-context";
import { useThemedStyles } from "../../src/theme/use-theme";
import { useScreenTitle } from "../../src/ui/app-shell-context";

const RATE_LABELS: Record<string, string> = {
	"0.75": "慢",
	"1": "标准",
	"1.25": "较快",
	"1.5": "快",
};

const RATE_OPTIONS = SPEECH_RATES.map((rate) => ({
	value: String(rate),
	label: RATE_LABELS[String(rate)] ?? "标准",
}));

function VoiceRow({
	label,
	selected,
	onPress,
}: {
	label: string;
	selected: boolean;
	onPress: () => void;
}) {
	const styles = useThemedStyles(createStyles);
	return (
		<Pressable
			accessibilityRole="button"
			accessibilityState={{ selected }}
			style={styles.row}
			onPress={onPress}
		>
			<Text style={styles.rowLabel} numberOfLines={1}>
				{label}
			</Text>
			{selected ? <Text style={styles.check}>✓</Text> : null}
		</Pressable>
	);
}

/** 语音设置：音色与语速都只作用于本机的系统朗读。 */
export default function SpeechScreen() {
	useScreenTitle("语音");
	const styles = useThemedStyles(createSettingsStyles);
	const { preferences, setPreference } = useThemePreference();
	const voices = useSpeechVoices();

	return (
		<SettingsPage>
			<SettingsSection
				title="音色"
				hint="使用系统提供的语音；列表来自当前设备。iOS 打开静音开关时听不到朗读。"
			>
				<VoiceRow
					label="系统默认"
					selected={preferences.speechVoiceID === null}
					onPress={() => setPreference("speechVoiceID", null)}
				/>
				{voices.map((voice) => (
					<VoiceRow
						key={voice.id}
						label={`${voice.name}（${voice.language}）`}
						selected={preferences.speechVoiceID === voice.id}
						onPress={() => setPreference("speechVoiceID", voice.id)}
					/>
				))}
				{voices.length === 0 ? <Text style={styles.sectionHint}>当前设备没有可用语音</Text> : null}
			</SettingsSection>

			<SettingsSection title="语速" hint="对下一次朗读生效。">
				<Segmented
					options={RATE_OPTIONS}
					value={String(preferences.speechRate)}
					onChange={(value) => setPreference("speechRate", normalizeSpeechRate(value))}
				/>
			</SettingsSection>
		</SettingsPage>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		row: { flexDirection: "row", alignItems: "center", gap: 8, paddingVertical: 8 },
		rowLabel: { flex: 1, fontSize: 14, color: colors.text },
		check: { fontSize: 14, fontWeight: "700", color: colors.accent },
	});
}
