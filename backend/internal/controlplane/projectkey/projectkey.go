// Package projectkey 统一控制面的项目聚合键。
//
// OpenCode 给所有无提交的 git 仓库都报 id "global"，直接聚合会把它们混成
// 一个项目；此时拼上 canonical 才能区分。控制面 API 与调度器必须用同一个
// 键，否则同一项目会被当成两个。
package projectkey

// Key 把 OpenCode 的 project id 转成控制面的聚合键。
//
// OpenCode 给所有无提交的 git 仓库都报 id "global"，直接聚合会把它们混成
// 一个项目；此时拼上 canonical 才能区分。其余 id 原样返回。
func Key(projectID, canonical string) string {
	if projectID == "global" {
		return projectID + ":" + canonical
	}
	return projectID
}
