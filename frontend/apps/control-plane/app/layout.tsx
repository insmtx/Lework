import type { Metadata, Viewport } from "next";
import "./globals.css";

export const metadata: Metadata = {
	title: "Lework Control Plane",
	description: "Browser control plane for Lework agents and projects",
};

// 手机浏览器：让页面延伸到刘海/圆角下方，同时用 resizes-content 让软键盘
// 压缩可视区域而不是盖住底部 composer。
export const viewport: Viewport = {
	width: "device-width",
	initialScale: 1,
	viewportFit: "cover",
	interactiveWidget: "resizes-content",
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
	return (
		<html lang="zh-CN" className="h-full" suppressHydrationWarning>
			<head>
				{/* 首帧前定好主题，避免亮色页面闪一下再变暗。 */}
				<script
					dangerouslySetInnerHTML={{
						__html: `(function(){try{document.documentElement.setAttribute("data-lework-console","pc");var m=localStorage.getItem("lework-theme-mode");if(m!=="light"&&m!=="dark")m="system";var d=m==="dark"||(m==="system"&&window.matchMedia("(prefers-color-scheme: dark)").matches);document.documentElement.classList.toggle("dark",d);document.documentElement.style.colorScheme=d?"dark":"light";}catch(e){}})();`,
					}}
				/>
			</head>
			<body className="h-full bg-background text-foreground antialiased">{children}</body>
		</html>
	);
}
