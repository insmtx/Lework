// Package mqtest 保留控制面测试使用的构造入口，实现已提升为 mq.MemoryBus。
package mqtest

import "github.com/insmtx/lework/backend/internal/infra/mq"

// Bus 是 mq.MemoryBus 的别名，保持既有测试的 *mqtest.Bus 签名。
type Bus = mq.MemoryBus

// New 创建空的进程内总线。
func New() *Bus { return mq.NewMemory() }
