// config 包提供主线进程共享的配置结构。
//
// 控制面与节点 agent 各自还有专属配置（internal/controlplane/config、
// internal/agentd/config）；这里只保留统一 lework.yaml 共用的两段。
package config

// NATSConfig 是 NATS 消息队列的配置结构
type NATSConfig struct {
	URL string `yaml:"url,omitempty" json:"url,omitempty"` // NATS 服务地址
}

// DatabaseConfig 是数据库的配置结构
type DatabaseConfig struct {
	URL   string `yaml:"url,omitempty"`   // 数据库连接地址
	Debug bool   `yaml:"debug,omitempty"` // 是否启用调试模式
}
