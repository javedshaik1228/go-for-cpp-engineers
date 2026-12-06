package payment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"

	"example.com/payd/internal/ledger"
	"example.com/payd/internal/money"
	"example.com/payd/internal/outbox"
	"example.com/payd/internal/risk"
)

var (
	// ErrNotFound: no such payment for this merchant.
	ErrNotFound = errors.New("payment: not found")
	// ErrAcquirerUnavailable: no bank could be reached. Nothing was
	// charged, so the request is safe to retry with the same idempotency key.
	ErrAcquirerUnavailable = errors.New("payment: acquirer unavailable")
	// ErrOutcomeUnknown: a bank call timed out after it was sent, so it may
	// have happened. Only a retry with the same idempotency key resolves it.
	ErrOutcomeUnknown = errors.New("payment: acquirer outcome unknown")
	// ErrExists: Create with an ID that's already stored.
	ErrExists = errors.New("payment: already exists")
	// ErrConflict: Update lost a race with another writer. Re-read and
	// decide again; never retry the same write blindly.
	ErrConflict = errors.New("payment: concurrent update")
)

// RiskEvaluator scores a payment. *risk.Engine implements it.
type RiskEvaluator interface {
	Evaluate(ctx context.Context, req risk.Request) (risk.Decision, error)
}

// AuthRequest asks a bank to reserve funds.
type AuthRequest struct {
	// Acquirer, if set, pins the request to that bank. Retries after an
	// ambiguous failure must go back to the same bank: its idempotency key
	// means nothing to any other bank.
	Acquirer       string
	IdempotencyKey string // the bank charges at most once per key
	PaymentID      string
	MerchantID     string
	Amount         money.Amount
	Source         string
}

// AuthResult is the bank's answer. A decline is a result, not an error.
type AuthResult struct {
	Approved    bool
	Acquirer    string
	Reference   string
	DeclineCode string
}

// OpRequest is a follow-up operation on an authorization: capture, void or
// refund.
type OpRequest struct {
	IdempotencyKey string
	PaymentID      string
	Acquirer       string
	Reference      string
	Amount         money.Amount
}

// Acquirer is the bank side. Errors mean "we don't know or couldn't reach
// the bank"; wrap ErrAcquirerUnavailable when nothing happened.
type Acquirer interface {
	Authorize(ctx context.Context, r AuthRequest) (AuthResult, error)
	Capture(ctx context.Context, r OpRequest) error
	Void(ctx context.Context, r OpRequest) error
	Refund(ctx context.Context, r OpRequest) error
}

const (
	EventsTopic     = "payment.events"
	EventAuthorized = "payment.authorized"
	EventCaptured   = "payment.captured"
	EventVoided     = "payment.voided"
	EventRefunded   = "payment.refunded"
	EventDeclined   = "payment.declined"
	EventFailed     = "payment.failed"
)

// Transactor runs ledger, payment, and outbox writes inside one atomic
// transaction. Postgres implements it via pgstore.Transactor; MemTransactor
// provides the same contract in memory.
type Transactor interface {
	Run(ctx context.Context, fn func(ledger.Store, Repository, outbox.Store) error) error
}

// Repository stores payments. Get must scope by merchant: a merchant can
// never read another merchant's payment, even by guessing its ID. Create
// fails with ErrExists on a duplicate ID; Update fails with ErrNotFound or
// ErrConflict (see Payment.Version). storetest.Payments is the contract.
type Repository interface {
	Create(ctx context.Context, p *Payment) error
	Get(ctx context.Context, merchantID, id string) (*Payment, error)
	Update(ctx context.Context, p *Payment) error
}

// Service orchestrates a payment: risk, bank, ledger, storage, and outbox.
type Service struct {
	Risk     RiskEvaluator
	Acquirer Acquirer
	Ledger   ledger.Store
	Payments Repository
	Outbox   outbox.Store     // optional; receives domain events inside the commit tx
	Tx       Transactor       // optional; when nil, stores run directly
	Notify   func()           // optional; wakes the outbox relay after tx commit
	Now      func() time.Time // nil means time.Now
}

// CreateRequest is a new payment from a merchant.
type CreateRequest struct {
	MerchantID     string
	FeeBPS         int64 // the merchant's fee, in basis points
	Amount         money.Amount
	Source         string
	Capture        bool   // authorize and capture in one call
	IdempotencyKey string // used to derive the bank-side keys

	// Resume fields, populated when retrying from an idempotency recovery point.
	PaymentID string // existing payment ID, if already created
	Acquirer  string // pinned bank after an ambiguous failure or crash
}

// RecoveryFunc persists progress along a write so a retry after a crash or
// timeout resumes instead of creating a second payment or calling another bank.
type RecoveryFunc func(ctx context.Context, point, paymentID, acquirer string)

type recoveryKey struct{}
type payoutIDKey struct{}

// WithRecovery attaches fn to ctx so Service and acquirer.Router can persist
// recovery points without importing internal/idempotency.
func WithRecovery(ctx context.Context, fn RecoveryFunc) context.Context {
	return context.WithValue(ctx, recoveryKey{}, fn)
}

// WithPayoutID supplies a pre-assigned payout ID from an idempotency record so
// a retry after a crash reuses the same ledger entry ID.
func WithPayoutID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, payoutIDKey{}, id)
}

// ReportAcquirer records which bank is handling paymentID, so a retry after a
// crash or timeout goes back to the same bank via AuthRequest.Acquirer.
func ReportAcquirer(ctx context.Context, paymentID, acquirer string) {
	reportRecovery(ctx, "authorizing", paymentID, acquirer)
}

func reportRecovery(ctx context.Context, point, paymentID, acquirer string) {
	if fn, ok := ctx.Value(recoveryKey{}).(RecoveryFunc); ok && fn != nil {
		fn(ctx, point, paymentID, acquirer)
	}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Create runs a new payment through risk and authorization, and captures
// it when req.Capture is set. A risk or bank decline returns the declined
// or failed payment and a nil error: the payment exists either way.
//
// When req.PaymentID is set (resuming from an idempotency recovery point),
// Create loads that payment and picks up from its current status, pinning
// req.Acquirer if an earlier attempt reached a bank.
func (s *Service) Create(ctx context.Context, req CreateRequest) (*Payment, error) {
	var (
		p   *Payment
		err error
	)
	if req.PaymentID != "" {
		p, err = s.Payments.Get(ctx, req.MerchantID, req.PaymentID)
		if err != nil {
			return nil, err
		}
	} else {
		id, err := newID("pay_")
		if err != nil {
			return nil, err
		}
		p, err = New(id, req.MerchantID, req.Amount, s.now())
		if err != nil {
			return nil, err
		}
		p.Source = req.Source
		if err := s.Payments.Create(ctx, p); err != nil {
			return nil, err
		}
		reportRecovery(ctx, "created", p.ID, "")
	}

	key := req.IdempotencyKey
	if key == "" {
		key = p.ID
	}

	switch p.Status {
	case StatusDeclined, StatusFailed, StatusCaptured, StatusVoided, StatusPartiallyRefunded, StatusRefunded:
		return p, nil
	case StatusAuthorized:
		if !req.Capture {
			return p, nil
		}
		return s.capture(ctx, p, p.Amount, req.FeeBPS, key)
	case StatusCreated:
	}

	d, err := s.Risk.Evaluate(ctx, risk.Request{PaymentID: p.ID, MerchantID: p.MerchantID, Amount: p.Amount, Source: p.Source})
	if err != nil {
		return nil, fmt.Errorf("payment: risk: %w", err)
	}
	p.RiskScore = d.Score
	if !d.Allow {
		p.FailureReason = "risk: " + d.Reason
		if err := p.Decline(s.now()); err != nil {
			return nil, err
		}
		if err := s.commit(ctx, p, nil, EventDeclined); err != nil {
			return nil, err
		}
		return p, nil
	}

	res, err := s.Acquirer.Authorize(ctx, AuthRequest{
		Acquirer:       req.Acquirer,
		IdempotencyKey: key + ":authorize",
		PaymentID:      p.ID,
		MerchantID:     p.MerchantID,
		Amount:         p.Amount,
		Source:         p.Source,
	})
	if err != nil {
		if req.Acquirer == "" && errors.Is(err, ErrAcquirerUnavailable) {
			// No bank charged: allow the next retry to pick any healthy bank.
			reportRecovery(ctx, "created", p.ID, "")
		}
		// The payment stays "created": a retry can pick up from here.
		return nil, fmt.Errorf("payment: authorize %s: %w", p.ID, err)
	}
	p.Acquirer, p.AcquirerRef = res.Acquirer, res.Reference
	if !res.Approved {
		p.FailureReason = "declined by acquirer: " + res.DeclineCode
		if err := p.Fail(s.now()); err != nil {
			return nil, err
		}
		if err := s.commit(ctx, p, nil, EventFailed); err != nil {
			return nil, err
		}
		return p, nil
	}
	if err := p.Authorize(s.now()); err != nil {
		return nil, err
	}
	if err := s.commit(ctx, p, nil, EventAuthorized); err != nil {
		return nil, err
	}
	reportRecovery(ctx, "authorized", p.ID, p.Acquirer)
	if !req.Capture {
		return p, nil
	}
	return s.capture(ctx, p, p.Amount, req.FeeBPS, key)
}

// Get returns one of the merchant's payments.
func (s *Service) Get(ctx context.Context, merchantID, id string) (*Payment, error) {
	return s.Payments.Get(ctx, merchantID, id)
}

// Capture claims amount of an authorized payment; a zero amount means the
// full authorized amount.
func (s *Service) Capture(ctx context.Context, merchantID, id string, amount money.Amount, feeBPS int64, key string) (*Payment, error) {
	p, err := s.Payments.Get(ctx, merchantID, id)
	if err != nil {
		return nil, err
	}
	if amount.IsZero() {
		amount = p.Amount
	}
	return s.capture(ctx, p, amount, feeBPS, keyOr(key, p.ID))
}

func (s *Service) capture(ctx context.Context, p *Payment, amount money.Amount, feeBPS int64, key string) (*Payment, error) {
	// Validate against the state machine before calling the bank.
	if err := Transition(p.Status, StatusCaptured); err != nil {
		return nil, err
	}
	if err := p.checkAmount(amount, p.Amount); err != nil {
		return nil, err
	}
	fee, err := Fee(amount, feeBPS)
	if err != nil {
		return nil, err
	}
	if err := s.Acquirer.Capture(ctx, s.op(p, key+":capture", amount)); err != nil {
		return nil, fmt.Errorf("payment: capture %s: %w", p.ID, err)
	}
	if err := p.Capture(amount, s.now()); err != nil {
		return nil, err
	}
	entry := captureEntry(p, amount, fee)
	if err := s.commit(ctx, p, &entry, EventCaptured); err != nil {
		return nil, err
	}
	return p, nil
}

// Void cancels an uncaptured authorization.
func (s *Service) Void(ctx context.Context, merchantID, id, key string) (*Payment, error) {
	p, err := s.Payments.Get(ctx, merchantID, id)
	if err != nil {
		return nil, err
	}
	if err := Transition(p.Status, StatusVoided); err != nil {
		return nil, err
	}
	if err := s.Acquirer.Void(ctx, s.op(p, keyOr(key, p.ID)+":void", p.Amount)); err != nil {
		return nil, fmt.Errorf("payment: void %s: %w", p.ID, err)
	}
	if err := p.Void(s.now()); err != nil {
		return nil, err
	}
	if err := s.commit(ctx, p, nil, EventVoided); err != nil {
		return nil, err
	}
	return p, nil
}

// Refund returns amount of a captured payment to the customer. The merchant
// bears the refund; payd keeps its fee.
func (s *Service) Refund(ctx context.Context, merchantID, id string, amount money.Amount, key string) (*Payment, error) {
	p, err := s.Payments.Get(ctx, merchantID, id)
	if err != nil {
		return nil, err
	}
	// Dry-run the change on a copy so the bank is only called for a refund
	// the state machine allows.
	probe := *p
	if err := probe.Refund(amount, s.now()); err != nil {
		return nil, err
	}
	if err := s.Acquirer.Refund(ctx, s.op(p, keyOr(key, p.ID)+":refund", amount)); err != nil {
		return nil, fmt.Errorf("payment: refund %s: %w", p.ID, err)
	}
	if err := p.Refund(amount, s.now()); err != nil {
		return nil, err
	}
	entry := refundEntry(p, amount)
	if err := s.commit(ctx, p, &entry, EventRefunded); err != nil {
		return nil, err
	}
	return p, nil
}

// Balance returns what payd owes the merchant, per currency it has used.
func (s *Service) Balance(ctx context.Context, merchantID string) ([]money.Amount, error) {
	var out []money.Amount
	for _, c := range []money.Currency{money.JPY, money.INR, money.SAR, money.AED, money.USD} {
		b, err := s.Ledger.Balance(ctx, PayableAccount(merchantID, c))
		if errors.Is(err, ledger.ErrAccountNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		owed, err := b.Neg() // a liability carries a credit (negative) balance
		if err != nil {
			return nil, err
		}
		out = append(out, owed)
	}
	return out, nil
}

func (s *Service) op(p *Payment, key string, amount money.Amount) OpRequest {
	return OpRequest{IdempotencyKey: key, PaymentID: p.ID, Acquirer: p.Acquirer, Reference: p.AcquirerRef, Amount: amount}
}

func (s *Service) runTx(ctx context.Context, fn func(ledger.Store, Repository, outbox.Store) error) error {
	if s.Tx != nil {
		return s.Tx.Run(ctx, fn)
	}
	return fn(s.Ledger, s.Payments, s.Outbox)
}

// commit persists the payment state transition, optional ledger entry, and
// optional outbox event in one transaction. Updates run before ledger posts so
// concurrent writers fail fast with ErrConflict before writing postings, and a
// copy is updated so InTx retries start from the pre-update Version.
func (s *Service) commit(ctx context.Context, p *Payment, entry *ledger.Entry, eventType string) error {
	var msg outbox.Message
	hasEvent := s.Outbox != nil && eventType != ""
	if hasEvent {
		var err error
		msg, err = buildEvent(p, eventType, s.now())
		if err != nil {
			return err
		}
	}
	snapshot := *p
	err := s.runTx(ctx, func(led ledger.Store, repo Repository, ob outbox.Store) error {
		probe := snapshot
		if err := repo.Update(ctx, &probe); err != nil {
			return err
		}
		if entry != nil {
			if err := postEntry(ctx, led, &probe, *entry); err != nil {
				return err
			}
		}
		if hasEvent && ob != nil {
			if err := ob.Append(ctx, msg); err != nil {
				return fmt.Errorf("payment: outbox: %w", err)
			}
		}
		snapshot = probe
		return nil
	})
	if err != nil {
		return err
	}
	*p = snapshot
	// Wake the outbox relay only after commit: waking it inside the tx races
	// with Postgres MVCC visibility and makes it miss the newly appended row.
	if hasEvent && s.Notify != nil {
		s.Notify()
	}
	return nil
}

type eventEnvelope struct {
	ID        string      `json:"id"`
	Type      string      `json:"type"`
	CreatedAt time.Time   `json:"created_at"`
	Data      paymentData `json:"data"`
}

type riskData struct {
	Score int `json:"score"`
}

type paymentData struct {
	ID             string    `json:"id"`
	Status         string    `json:"status"`
	Amount         int64     `json:"amount"`
	Currency       string    `json:"currency"`
	AmountCaptured int64     `json:"amount_captured"`
	AmountRefunded int64     `json:"amount_refunded"`
	Acquirer       string    `json:"acquirer,omitempty"`
	Risk           riskData  `json:"risk"`
	FailureReason  string    `json:"failure_reason,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func buildEvent(p *Payment, eventType string, now time.Time) (outbox.Message, error) {
	id, err := newID("evt_")
	if err != nil {
		return outbox.Message{}, err
	}
	created := now.UTC()
	payload, err := json.Marshal(eventEnvelope{
		ID:        id,
		Type:      eventType,
		CreatedAt: created,
		Data: paymentData{
			ID:             p.ID,
			Status:         p.Status.String(),
			Amount:         p.Amount.Minor(),
			Currency:       p.Amount.Currency().Code(),
			AmountCaptured: p.Captured.Minor(),
			AmountRefunded: p.Refunded.Minor(),
			Acquirer:       p.Acquirer,
			Risk:           riskData{Score: p.RiskScore},
			FailureReason:  p.FailureReason,
			CreatedAt:      p.CreatedAt.UTC(),
			UpdatedAt:      p.UpdatedAt.UTC(),
		},
	})
	if err != nil {
		return outbox.Message{}, fmt.Errorf("payment: marshal event: %w", err)
	}
	return outbox.Message{
		ID:        id,
		Topic:     EventsTopic,
		Key:       p.MerchantID,
		EventType: eventType,
		Payload:   payload,
		CreatedAt: created,
	}, nil
}

// postEntry records an entry, creating the three accounts it uses on first use.
func postEntry(ctx context.Context, led ledger.Store, p *Payment, e ledger.Entry) error {
	c := p.Amount.Currency()
	if err := ensureAccounts(ctx, led,
		ledger.Account{ID: ReceivableAccount(p.Acquirer, c), Type: ledger.Asset, Currency: c},
		ledger.Account{ID: PayableAccount(p.MerchantID, c), Type: ledger.Liability, Currency: c},
		ledger.Account{ID: FeesAccount(c), Type: ledger.Revenue, Currency: c},
	); err != nil {
		return err
	}
	if _, err := led.Post(ctx, e); err != nil {
		return fmt.Errorf("payment: ledger: %w", err)
	}
	return nil
}

func ensureAccounts(ctx context.Context, led ledger.Store, accounts ...ledger.Account) error {
	for _, a := range accounts {
		if err := led.CreateAccount(ctx, a); err != nil && !errors.Is(err, ledger.ErrAccountExists) {
			return err
		}
	}
	return nil
}

// Payout is money sent from a merchant's balance to the merchant's bank
// account. The ledger entry is the record: its ID is the payout ID.
type Payout struct {
	ID         string
	MerchantID string
	Amount     money.Amount
	CreatedAt  time.Time
}

// Payout moves amount out of what payd owes the merchant. It fails with
// ledger.ErrInsufficientFunds rather than overdraw the balance, however
// many payouts race: the balance check and the debit are one atomic Post.
//
// Refunds, unlike payouts, may push a merchant negative: the money has
// already gone back to the customer, and payd recovers it from the
// merchant's next captures.
func (s *Service) Payout(ctx context.Context, merchantID string, amount money.Amount) (*Payout, error) {
	if amount.Currency().IsZero() || amount.Minor() <= 0 {
		return nil, fmt.Errorf("%w: %v", ErrInvalidAmount, amount)
	}
	id, _ := ctx.Value(payoutIDKey{}).(string)
	if id == "" {
		var err error
		id, err = newID("po_")
		if err != nil {
			return nil, err
		}
		reportRecovery(ctx, "created", id, "")
	}
	c := amount.Currency()
	payable := PayableAccount(merchantID, c)
	var e ledger.Entry
	err := s.runTx(ctx, func(led ledger.Store, _ Repository, _ outbox.Store) error {
		if err := ensureAccounts(ctx, led,
			ledger.Account{ID: payable, Type: ledger.Liability, Currency: c},
			ledger.Account{ID: PayoutsAccount(c), Type: ledger.Liability, Currency: c},
		); err != nil {
			return err
		}
		var err error
		e, err = led.Post(ctx, ledger.Entry{
			ID:          id,
			Description: "payout " + merchantID,
			Postings: []ledger.Posting{
				{Account: payable, Amount: amount},                                  // we owe the merchant less
				{Account: PayoutsAccount(c), Amount: money.New(-amount.Minor(), c)}, // and owe the bank transfer
			},
			NoOverdraft: []ledger.AccountID{payable},
		})
		return err
	})
	if err != nil {
		if errors.Is(err, ledger.ErrEntryExists) {
			// A prior attempt crashed right after posting this entry.
			return &Payout{ID: id, MerchantID: merchantID, Amount: amount, CreatedAt: s.now()}, nil
		}
		return nil, fmt.Errorf("payment: payout: %w", err)
	}
	return &Payout{ID: e.ID, MerchantID: merchantID, Amount: amount, CreatedAt: e.CreatedAt}, nil
}

// Ledger account names.
func ReceivableAccount(acquirer string, c money.Currency) ledger.AccountID {
	return ledger.AccountID("acquirer:" + acquirer + ":receivable:" + c.Code())
}

func PayableAccount(merchantID string, c money.Currency) ledger.AccountID {
	return ledger.AccountID("merchant:" + merchantID + ":payable:" + c.Code())
}

func FeesAccount(c money.Currency) ledger.AccountID {
	return ledger.AccountID("revenue:fees:" + c.Code())
}

// PayoutsAccount holds payouts on their way to merchants' banks.
func PayoutsAccount(c money.Currency) ledger.AccountID {
	return ledger.AccountID("payouts:in-flight:" + c.Code())
}

// captureEntry: the bank owes us amount; we owe the merchant amount-fee and
// keep fee.
func captureEntry(p *Payment, amount, fee money.Amount) ledger.Entry {
	c := amount.Currency()
	e := ledger.Entry{
		Description: "capture " + p.ID,
		Postings: []ledger.Posting{
			{Account: ReceivableAccount(p.Acquirer, c), Amount: amount},
			{Account: PayableAccount(p.MerchantID, c), Amount: money.New(-(amount.Minor() - fee.Minor()), c)},
		},
	}
	if !fee.IsZero() {
		e.Postings = append(e.Postings, ledger.Posting{Account: FeesAccount(c), Amount: money.New(-fee.Minor(), c)})
	}
	return e
}

// refundEntry reverses amount between the merchant and the bank.
func refundEntry(p *Payment, amount money.Amount) ledger.Entry {
	c := amount.Currency()
	return ledger.Entry{
		Description: "refund " + p.ID,
		Postings: []ledger.Posting{
			{Account: PayableAccount(p.MerchantID, c), Amount: amount},
			{Account: ReceivableAccount(p.Acquirer, c), Amount: money.New(-amount.Minor(), c)},
		},
	}
}

// Fee returns bps basis points of a positive amount, rounded half up, in
// integer arithmetic that can't overflow.
func Fee(a money.Amount, bps int64) (money.Amount, error) {
	if bps < 0 || bps > 10000 || a.Minor() < 0 {
		return money.Amount{}, fmt.Errorf("%w: fee of %d bps on %v", ErrInvalidAmount, bps, a)
	}
	// a*bps/10000 split as (q*10000 + r)*bps/10000 = q*bps + r*bps/10000,
	// so no intermediate exceeds MaxInt64 when bps <= 10000.
	q, r := a.Minor()/10000, a.Minor()%10000
	whole, rest := q*bps, (r*bps+5000)/10000
	if whole > math.MaxInt64-rest {
		return money.Amount{}, fmt.Errorf("%w: fee overflow", ErrInvalidAmount)
	}
	return money.New(whole+rest, a.Currency()), nil
}

func keyOr(key, fallback string) string {
	if key != "" {
		return key
	}
	return fallback
}

func newID(prefix string) (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("payment: new ID: %w", err)
	}
	return prefix + id.String(), nil
}
