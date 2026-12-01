package finance

import (
	"time"

	"github.com/uptrace/bun"

	"github.com/gastonlarap-a11y/app-finance/backend/shared/types"
)

// Expense kinds.
const (
	KindUnico  = "unico"  // pago único (un solo mes)
	KindCuotas = "cuotas" // compra en cuotas mensuales
)

// Expense is a purchase / commitment. For KindCuotas it spawns N Installments;
// for KindUnico it spawns exactly one. InstallmentAmount is the per-month value
// (for KindUnico it is the full amount).
type Expense struct {
	bun.BaseModel `bun:"table:expenses,alias:ex"`

	ID              int64     `bun:"id,pk,autoincrement" json:"id"`
	UserID          int64     `bun:"user_id,notnull" json:"userId"`
	Date            time.Time `bun:"date,notnull" json:"date"`
	Description     string    `bun:"description,notnull" json:"description"`
	Category        string    `bun:"category,notnull" json:"category"`
	Merchant        string    `bun:"merchant,notnull" json:"merchant"`
	BankDescription string    `bun:"bank_description,notnull" json:"bankDescription"` // the bank's descriptor once merged with a bank movement ("" = none)
	Note            string    `bun:"note,notnull" json:"note"`                        // the user's free text (SetExpenseNote); "" = none
	// A purchase in another currency keeps its pesos in InstallmentAmount (what
	// every total uses) plus the original: currency, total and the rate used.
	Currency          string        `bun:"currency,notnull" json:"currency"`              // "CLP" unless SetExpenseCurrency says otherwise
	OriginalAmount    string        `bun:"original_amount,notnull" json:"originalAmount"` // total in Currency; "" for CLP
	FxRate            string        `bun:"fx_rate,notnull" json:"fxRate"`                 // pesos per unit of Currency; "" for CLP
	CardID            *int64        `bun:"card_id" json:"cardId"`
	AccountID         *int64        `bun:"account_id" json:"accountId"` // paid from this account (nil = its card's, or none)
	Kind              string        `bun:"kind,notnull" json:"kind"`
	InstallmentAmount types.Decimal `bun:"installment_amount,notnull" json:"installmentAmount"`
	InstallmentsTotal int           `bun:"installments_total,notnull,default:1" json:"installmentsTotal"`
	CreatedAt         time.Time     `bun:"created_at,notnull,default:current_timestamp" json:"createdAt"`
	DeletedAt         *time.Time    `bun:",soft_delete" json:"deletedAt,omitempty"`
}
