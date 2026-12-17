package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ErrUserNotFound 表示账号不存在（被删除，或引用了已清理的 ID）。
var ErrUserNotFound = errors.New("user not found")

// ErrEmailTaken 表示邮箱已被注册；调用方据此返回 409 而不是 500。
var ErrEmailTaken = errors.New("email already registered")

// CountUsers 返回账号总数。
//
// 登录页需要判断「这是不是一台刚部署的控制面」：为 0 时展示初始化提示，
// 自动引导也用它决定是否创建默认管理员。
func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.WithContext(ctx).Model(&User{}).Count(&n).Error; err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return n, nil
}

// CreateUser 新建账号并返回落库后的记录（含生成的 UUID 与时间戳）。
//
// 邮箱统一小写去空格后才写入并判重：不做这步，Alice@Example.com 与
// alice@example.com 会变成两个账号，登录时谁也说不清哪个才是「她」。
// 判重同时依赖这里的预查询与 email 唯一索引——预查询给出可读错误，
// 唯一索引兜住并发注册的竞态。
//
// 调用方可以预置 ID：注册流程要先消费邀请码、再建账号，而邀请码记录的是
// 「未来用户 ID」，两处必须是同一个值，否则邀请码的 used_by 指向不存在的行。
func (s *Store) CreateUser(ctx context.Context, u User) (User, error) {
	user, err := createUserRow(s.db.WithContext(ctx), u)
	if err != nil {
		return User{}, s.classifyUserWriteError(ctx, u.Email, err)
	}
	return user, nil
}

// CreateUserWithSession 在同一事务里创建账号与会话。
//
// 两行必须同生共死：会话写入失败时账号也回滚，避免用户重试注册只拿到
// email_taken 却无法登录。
func (s *Store) CreateUserWithSession(
	ctx context.Context,
	u User,
	tokenHash, userAgent string,
	ttl time.Duration,
) (User, UserSession, error) {
	if strings.TrimSpace(tokenHash) == "" {
		return User{}, UserSession{}, errors.New("session token hash is required")
	}

	var user User
	var session UserSession
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		created, err := createUserRow(tx, u)
		if err != nil {
			return err
		}
		createdSession, err := createSessionRow(tx, created.ID, tokenHash, userAgent, ttl)
		if err != nil {
			return err
		}
		user, session = created, createdSession
		return nil
	})
	if err != nil {
		return User{}, UserSession{}, s.classifyUserWriteError(ctx, u.Email, err)
	}
	return user, session, nil
}

// createUserRow 负责规范化邮箱、查重与写入，供单独建号与事务建号复用。
func createUserRow(db *gorm.DB, u User) (User, error) {
	email := normalizeEmail(u.Email)
	if email == "" {
		return User{}, errors.New("user email is required")
	}

	// 用 Find 而非 First：未命中是正常分支，不应产生 record not found 日志。
	var existing []User
	if err := db.Where("email = ?", email).Limit(1).Find(&existing).Error; err != nil {
		return User{}, fmt.Errorf("lookup user %q: %w", email, err)
	}
	if len(existing) > 0 {
		// 错误文本里不再带哈希或密码，只有邮箱本身。
		return User{}, fmt.Errorf("%w: %q", ErrEmailTaken, email)
	}

	if strings.TrimSpace(u.ID) == "" {
		u.ID = uuid.NewString()
	}
	u.Email = email
	if err := db.Create(&u).Error; err != nil {
		return User{}, fmt.Errorf("create user %q: %w", email, err)
	}
	return u, nil
}

// classifyUserWriteError 把并发写入撞上唯一索引的错误归类为 ErrEmailTaken。
//
// 预查询能挡住绝大多数重复，但两个并发注册可能同时通过预查询；此时唯一索引
// 报错，事后按邮箱再查一次即可确认冲突，不必依赖各数据库驱动的错误码。
func (s *Store) classifyUserWriteError(ctx context.Context, email string, err error) error {
	if err == nil || errors.Is(err, ErrEmailTaken) {
		return err
	}
	normalized := normalizeEmail(email)
	if normalized == "" {
		return err
	}
	if _, found, lookupErr := s.UserByEmail(ctx, normalized); lookupErr == nil && found {
		return fmt.Errorf("%w: %q", ErrEmailTaken, normalized)
	}
	return err
}

// UserByEmail 按邮箱查账号；未找到时 ok 为 false 且不视为错误，
// 因为「邮箱不存在」在登录流程里与密码错误一样是正常分支。
func (s *Store) UserByEmail(ctx context.Context, email string) (User, bool, error) {
	var rows []User
	if err := s.db.WithContext(ctx).Where("email = ?", normalizeEmail(email)).Limit(1).Find(&rows).Error; err != nil {
		return User{}, false, fmt.Errorf("lookup user by email: %w", err)
	}
	if len(rows) == 0 {
		return User{}, false, nil
	}
	return rows[0], true, nil
}

// UserByID 按 ID 查账号；未找到时 ok 为 false，供中间件把失效会话当成未登录。
func (s *Store) UserByID(ctx context.Context, id string) (User, bool, error) {
	var rows []User
	if err := s.db.WithContext(ctx).Where("id = ?", id).Limit(1).Find(&rows).Error; err != nil {
		return User{}, false, fmt.Errorf("lookup user %q: %w", id, err)
	}
	if len(rows) == 0 {
		return User{}, false, nil
	}
	return rows[0], true, nil
}

// CreateSession 为用户签发一条会话记录，返回可直接使用的行（ID、过期时间等）。
//
// 入参是令牌哈希而非明文：明文只存在于调用方即将写进 cookie 的那个局部变量里。
// ttl 允许为负——那正是「立刻过期」的写法，测试与强制下线都会用到，因此这里
// 不校验符号。
func (s *Store) CreateSession(
	ctx context.Context,
	userID, tokenHash, userAgent string,
	ttl time.Duration,
) (UserSession, error) {
	return createSessionRow(s.db.WithContext(ctx), userID, tokenHash, userAgent, ttl)
}

// createSessionRow 写入会话行，供独立建会话与事务建号复用。
func createSessionRow(
	db *gorm.DB,
	userID, tokenHash, userAgent string,
	ttl time.Duration,
) (UserSession, error) {
	if strings.TrimSpace(userID) == "" {
		return UserSession{}, errors.New("session user id is required")
	}
	if strings.TrimSpace(tokenHash) == "" {
		return UserSession{}, errors.New("session token hash is required")
	}

	// 统一用 UTC：SQLite 把时间按带偏移的文本存储，若写入值分别落在夏令时
	// 前后，字符串比较会给出错误的先后关系；固定 UTC 后两侧都可比较。
	now := time.Now().UTC()
	session := UserSession{
		ID:         uuid.NewString(),
		UserID:     userID,
		TokenHash:  tokenHash,
		UserAgent:  userAgent,
		ExpiresAt:  now.Add(ttl),
		LastSeenAt: now,
	}
	if err := db.Create(&session).Error; err != nil {
		return UserSession{}, fmt.Errorf("create session for user %q: %w", userID, err)
	}
	return session, nil
}

// SessionByTokenHash 按令牌哈希取出仍有效的会话。
//
// 过期条件写在 SQL 里（expires_at > now）而不是取回来再比较：判断只有一处，
// 数据库与 Go 两侧的时钟、时区不会给出互相矛盾的结果。已过期的行视为不存在，
// 调用方据此回 401。
func (s *Store) SessionByTokenHash(ctx context.Context, hash string) (UserSession, bool, error) {
	if strings.TrimSpace(hash) == "" {
		return UserSession{}, false, nil
	}

	var rows []UserSession
	err := s.db.WithContext(ctx).
		Where("token_hash = ? AND expires_at > ?", hash, time.Now().UTC()).
		Limit(1).
		Find(&rows).Error
	if err != nil {
		return UserSession{}, false, fmt.Errorf("lookup session: %w", err)
	}
	if len(rows) == 0 {
		return UserSession{}, false, nil
	}
	return rows[0], true, nil
}

// DeleteSession 删除一条会话。
//
// 行不存在时不报错：登出接口会被重复调用（刷新页面、多标签页同时退出），
// 让「已经登出」变成失败只会制造无意义的 404。
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("session id is required")
	}
	if err := s.db.WithContext(ctx).Delete(&UserSession{}, "id = ?", id).Error; err != nil {
		return fmt.Errorf("delete session %q: %w", id, err)
	}
	return nil
}

// errSessionNotFound 标识「会话行已经不存在」。当前唯一调用方是滑动续期，
// 它会刻意忽略写库错误，所以还没有 errors.Is 的消费者；保留哨兵是为了让
// 「会话已登出」与「数据库故障」在测试或未来的清理任务里仍可区分，而不必
// 解析错误文本。
var errSessionNotFound = errors.New("session not found")

// TouchSession 刷新一条会话的过期时间与最后活跃时间，实现滑动续期。
//
// 单条 UPDATE 同时写两列：分成两次写会让会话出现「过期时间已延长、活跃时间还是
// 旧的」的中间态，续期节奏判断因此失真。过期时间由调用方计算并传入，存储层不
// 引入 TTL 语义，避免同一策略在多层各实现一遍。
//
// 行不存在时返回包装了 errSessionNotFound 的错误：会话可能刚被登出，调用方
// 需要知道这次续期没有生效，而不是默默当成成功。
func (s *Store) TouchSession(ctx context.Context, sessionID string, expiresAt, lastSeen time.Time) error {
	if strings.TrimSpace(sessionID) == "" {
		return errors.New("session id is required")
	}

	// Select + struct：选中字段即使是零值也写入，未选中的列（token_hash、
	// user_id、user_agent、created_at）不会被这条语句碰到。
	updates := UserSession{ExpiresAt: expiresAt.UTC(), LastSeenAt: lastSeen.UTC()}
	res := s.db.WithContext(ctx).
		Model(&UserSession{}).
		Where("id = ?", sessionID).
		Select("expires_at", "last_seen_at").
		Updates(updates)
	if res.Error != nil {
		return fmt.Errorf("touch session %q: %w", sessionID, res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("touch session %q: %w", sessionID, errSessionNotFound)
	}
	return nil
}

// UpdateUserPassword 覆盖账号的密码哈希。
//
// 只改哈希列：会话吊销是调用方的决定（改密码要踢掉其他设备，但当前设备
// 应当继续可用），存储层不该替它做全量删除。
func (s *Store) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(passwordHash) == "" {
		return errors.New("user id and password hash are required")
	}
	res := s.db.WithContext(ctx).Model(&User{}).
		Where("id = ?", userID).
		UpdateColumns(map[string]any{"password_hash": passwordHash, "updated_at": time.Now().UTC()})
	if res.Error != nil {
		return fmt.Errorf("update password for user %q: %w", userID, res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrUserNotFound
	}
	return nil
}

// ResetUserPassword 在一个事务里覆盖密码并吊销该账号全部会话。
//
// 管理员重置密码时「改密」与「踢掉旧会话」必须同生共死：只写一半会让泄露的
// 旧令牌在改密后继续有效，而这正是重置要消除的风险。
func (s *Store) ResetUserPassword(ctx context.Context, userID, passwordHash string) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(passwordHash) == "" {
		return errors.New("user id and password hash are required")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&User{}).
			Where("id = ?", userID).
			UpdateColumns(map[string]any{"password_hash": passwordHash, "updated_at": time.Now().UTC()})
		if res.Error != nil {
			return fmt.Errorf("update password for user %q: %w", userID, res.Error)
		}
		if res.RowsAffected == 0 {
			return ErrUserNotFound
		}
		if err := tx.Delete(&UserSession{}, "user_id = ?", userID).Error; err != nil {
			return fmt.Errorf("delete sessions for user %q: %w", userID, err)
		}
		return nil
	})
}

// DeleteOtherUserSessions 吊销某账号除 keepSessionID 之外的全部会话。
//
// keepSessionID 为空表示「全部吊销」：本机回环身份没有会话行，改密后的
// 清理语义与「踢掉其他设备」一致。
func (s *Store) DeleteOtherUserSessions(ctx context.Context, userID, keepSessionID string) error {
	if strings.TrimSpace(userID) == "" {
		return errors.New("session user id is required")
	}
	query := s.db.WithContext(ctx).Where("user_id = ?", userID)
	if strings.TrimSpace(keepSessionID) != "" {
		query = query.Where("id <> ?", keepSessionID)
	}
	if err := query.Delete(&UserSession{}).Error; err != nil {
		return fmt.Errorf("delete other sessions for user %q: %w", userID, err)
	}
	return nil
}

// DeleteUserSessions 清空某个用户的全部会话。
//
// 改密、禁用或移除账号时必须调用：只改密码而留着旧会话，等于让泄露的令牌
// 继续有效。空 userID 视为调用方错误，避免误删全表。
func (s *Store) DeleteUserSessions(ctx context.Context, userID string) error {
	if strings.TrimSpace(userID) == "" {
		return errors.New("session user id is required")
	}
	if err := s.db.WithContext(ctx).Delete(&UserSession{}, "user_id = ?", userID).Error; err != nil {
		return fmt.Errorf("delete sessions for user %q: %w", userID, err)
	}
	return nil
}

// FirstAdminUser 返回最早创建的可用管理员账号。
//
// 本机回环请求要落到「一个真实账号」而不是部署级身份，否则本机的节点归属
// 与手机上同一账号看到的节点会对不上。选最早创建的那个：自动引导建的 admin
// 永远排在最前，后续新增的管理员不会抢走本机语义。
//
// 停用账号不参与：一个被禁用的管理员不应该继续代表部署者。
func (s *Store) FirstAdminUser(ctx context.Context) (User, bool, error) {
	var rows []User
	err := s.db.WithContext(ctx).
		Where("role = ? AND status = ?", "admin", "active").
		Order("created_at ASC").
		Limit(1).
		Find(&rows).Error
	if err != nil {
		return User{}, false, fmt.Errorf("lookup first admin: %w", err)
	}
	if len(rows) == 0 {
		return User{}, false, nil
	}
	return rows[0], true, nil
}

// normalizeEmail 把邮箱收敛成存储与比较的唯一形式（小写、去首尾空格）。
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
