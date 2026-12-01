package finance

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/gastonlarap-a11y/app-finance/backend/shared/types"
)

// Income is an extra income / bono for a given month. The salary lives apart:
// period_salaries (confirmed) and salary_plans (the base), read through salaryByMonth.
type Income struct {
	bun.BaseModel `bun:"table:incomes,alias:i"`

	ID          int64         `bun:"id,pk,autoincrement" json:"id"`
	UserID      int64         `bun:"user_id,notnull" json:"userId"`
	Period      string        `bun:"period,notnull" json:"period"` // YYYY-MM
	Description string        `bun:"description,notnull" json:"description"`
	Amount      types.Decimal `bun:"amount,notnull" json:"amount"`
	AccountID   *int64        `bun:"account_id" json:"accountId"` // lands in this account (nil = none)
	CreatedAt   time.Time     `bun:"created_at,notnull,default:current_timestamp" json:"createdAt"`
	DeletedAt   *time.Time    `bun:",soft_delete" json:"deletedAt,omitempty"`
}
