package usage

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"amc/internal/logging"
)

// DefaultDailyTokenLimit 是每日 token 硬上限的默认值（input + output 合计）。
//
// 取值口径：正常的一天（夜间整合 + 出卡 + 语音纠错 + 聊天）远低于这个数，
// 它要挡住的是**失控循环**——重试风暴、提示注入诱导的反复调用、调度器并发重复跑，
// 一天烧掉几十美元的那种。2,000,000 tokens 按主流模型折算大约是几美元量级。
// 需要更多额度时用 AMC_DAILY_TOKEN_LIMIT 调高；设为 0 关闭上限。
const DefaultDailyTokenLimit int64 = 2_000_000

// ErrDailyLimitExceeded 表示今日用量已达上限，云端调用被拒绝。
var ErrDailyLimitExceeded = errors.New("今日云端 LLM 用量已达上限")

// LimitFromEnv 读取 AMC_DAILY_TOKEN_LIMIT；无法解析时退回默认值。
func LimitFromEnv() int64 {
	raw := strings.TrimSpace(os.Getenv("AMC_DAILY_TOKEN_LIMIT"))
	if raw == "" {
		return DefaultDailyTokenLimit
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		logging.Warn("AMC_DAILY_TOKEN_LIMIT=%q 无法解析，使用默认上限 %d", raw, DefaultDailyTokenLimit)
		return DefaultDailyTokenLimit
	}
	return n
}

// Budget 是每日 token 硬上限：调用前查当日累计用量，超限即拒绝。
//
// 计数口径是 `llm_usage` 里当天的 input+output 之和，由 SetUsageSink 同步写入，
// 所以「上一次成功调用」的用量已经落库、已经计入。并发在途的调用不计，
// 可能小幅超出上限——这是刻意的取舍：硬上限要挡住的是失控循环，不是做精确记账。
type Budget struct {
	DB    *sql.DB
	Limit int64
	// Now 可注入，便于测试；为空时用 time.Now。
	Now func() time.Time
}

// BudgetFunc 让调用方用闭包提供预算检查（例如 db 需要在调用时再取）。
type BudgetFunc func() error

// Check 实现 llm.Budget 接口。
func (f BudgetFunc) Check() error { return f() }

// Today 返回今日已用 token 数。
func (b *Budget) Today() (int64, error) {
	if b == nil || b.DB == nil {
		return 0, nil
	}
	now := time.Now
	if b.Now != nil {
		now = b.Now
	}
	var used int64
	err := b.DB.QueryRow(
		`SELECT COALESCE(SUM(input_tokens + output_tokens), 0) FROM llm_usage WHERE date = ?`,
		now().Format("2006-01-02")).Scan(&used)
	if err != nil {
		return 0, err
	}
	return used, nil
}

// Check 在今日用量已达上限时返回错误（包装 ErrDailyLimitExceeded）。
//
// 查询失败时**放行并告警**：DB 短暂被占用不应该让整机功能停摆，而上限要防的
// 是失控循环——那种情况下记账本身是正常的。
func (b *Budget) Check() error {
	if b == nil || b.DB == nil || b.Limit <= 0 {
		return nil
	}
	used, err := b.Today()
	if err != nil {
		logging.Warn("读取今日 LLM 用量失败（%v），本次调用不受每日上限约束", err)
		return nil
	}
	if used < b.Limit {
		return nil
	}
	return fmt.Errorf("%w（今日已用 %d tokens，上限 %d；可用 AMC_DAILY_TOKEN_LIMIT 调整，设为 0 关闭）",
		ErrDailyLimitExceeded, used, b.Limit)
}
