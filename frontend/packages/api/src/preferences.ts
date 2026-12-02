/**
 * ProcessDisplay 控制执行过程中「思考过程」的展示程度。
 *
 * hidden 完全不展示，brief 只给一段摘要，full 直接展开完整思考。
 */
export type ProcessDisplay = "hidden" | "brief" | "full";

/** ToolDisplay 控制工具调用卡片的默认形态。 */
export type ToolDisplay = "hidden" | "collapsed" | "expanded";

export const DEFAULT_PROCESS_DISPLAY: ProcessDisplay = "brief";
export const DEFAULT_TOOL_DISPLAY: ToolDisplay = "collapsed";

/** DEFAULT_PROJECT_PREFERENCE 是「进入新任务页时定位的项目」的账号级偏好键。 */
export const DEFAULT_PROJECT_PREFERENCE = "newtask.project";
