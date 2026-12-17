"use client";

import { highlightCode } from "@lework/code-highlight";
import { useMemo } from "react";

export function HighlightedCode({
	code,
	path,
	className,
}: {
	code: string;
	path: string;
	className?: string;
}) {
	const tokens = useMemo(() => highlightCode(code, path), [code, path]);
	return (
		<pre className={className}>
			{tokens.map((token, index) =>
				token.scope ? (
					<span key={`${index}-${token.scope}`} className={`lework-syntax-${token.scope}`}>
						{token.text}
					</span>
				) : (
					<span key={index}>{token.text}</span>
				),
			)}
		</pre>
	);
}
