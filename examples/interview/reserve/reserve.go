// Package reserve is the reference answer to Day 62's take-home: holding
// stock for a shopper for a few minutes while they pay, without ever
// selling more than exists.
//
// A reservation takes stock out of what's available until it's confirmed
// (the sale happened), cancelled, or expires. Expired reservations give
// their stock back without anyone having to call in: Available counts only
// live holds, and a sweeper drops expired ones from memory.
package reserve

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	ErrUnknownSKU  = errors.New("unknown sku")
	ErrOutOfStock  = errors.New("not enough stock available")
	ErrNotFound    = errors.New("reservation not found")
	ErrExpired     = errors.New("reservation expired")
	ErrConfirmed   = errors.New("reservation already confirmed")
	ErrBadQuantity = errors.New("quantity must be at least 1")
	ErrKeyReused   = errors.New("idempotency key reused with a different request")
)

// State is where a reservation stands.
type State string

const (
	Held      State = "held"
	Confirmed State = "confirmed"
	Cancelled State = "cancelled"
	Expired   State = "expired"
)

// Reservation is a hold on Quantity units of SKU.
type Reservation struct {
	ID        string    `json:"id"`
	SKU       string    `json:"sku"`
	Quantity  int       `json:"quantity"`
	State     State     `json:"state"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Item is a SKU's stock as a client sees it.
type Item struct {
	SKU       string `json:"sku"`
	Stock     int    `json:"stock"`     // units not yet sold
	Reserved  int    `json:"reserved"`  // units held by live reservations
	Available int    `json:"available"` // Stock - Reserved
}

// Service holds the stock and the reservations. One mutex guards both: every
// operation is a few map lookups, and one lock makes "check availability,
// then hold" atomic, which is the whole point.
type Service struct {
	ttl time.Duration

	mu    sync.Mutex
	stock map[string]int
	res   map[string]*Reservation
	idem  map[string]string // idempotency key -> reservation ID
}

// New returns a service with the given stock per SKU, holding reservations
// for ttl.
func New(stock map[string]int, ttl time.Duration) *Service {
	s := &Service{ttl: ttl, stock: map[string]int{}, res: map[string]*Reservation{}, idem: map[string]string{}}
	for sku, n := range stock {
		s.stock[sku] = n
	}
	return s
}

// expireLocked marks r expired if its time has passed.
func (s *Service) expireLocked(r *Reservation, now time.Time) {
	if r.State == Held && !now.Before(r.ExpiresAt) {
		r.State = Expired
	}
}

func (s *Service) reservedLocked(sku string, now time.Time) int {
	n := 0
	for _, r := range s.res {
		s.expireLocked(r, now)
		if r.SKU == sku && r.State == Held {
			n += r.Quantity
		}
	}
	return n
}

// Reserve holds quantity units of sku. With a non-empty key, a retry of the
// same request returns the same reservation instead of holding twice.
func (s *Service) Reserve(sku string, quantity int, key string) (Reservation, error) {
	if quantity < 1 {
		return Reservation{}, ErrBadQuantity
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.idem[key]; ok && key != "" {
		r := s.res[id]
		if r.SKU != sku || r.Quantity != quantity {
			return Reservation{}, ErrKeyReused
		}
		s.expireLocked(r, time.Now())
		return *r, nil
	}
	stock, ok := s.stock[sku]
	if !ok {
		return Reservation{}, ErrUnknownSKU
	}
	now := time.Now()
	if avail := stock - s.reservedLocked(sku, now); avail < quantity {
		return Reservation{}, fmt.Errorf("%w: %d available, %d requested", ErrOutOfStock, avail, quantity)
	}
	r := &Reservation{ID: newID(), SKU: sku, Quantity: quantity, State: Held, ExpiresAt: now.Add(s.ttl)}
	s.res[r.ID] = r
	if key != "" {
		s.idem[key] = r.ID
	}
	return *r, nil
}

// Confirm turns a live hold into a sale: the units leave stock for good.
// Confirming twice is fine.
func (s *Service) Confirm(id string) (Reservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.res[id]
	if !ok {
		return Reservation{}, ErrNotFound
	}
	s.expireLocked(r, time.Now())
	switch r.State {
	case Confirmed:
		return *r, nil
	case Expired:
		return *r, ErrExpired
	case Cancelled:
		return *r, ErrNotFound
	}
	r.State = Confirmed
	s.stock[r.SKU] -= r.Quantity
	return *r, nil
}

// Cancel releases a live hold. Cancelling an expired or cancelled one is
// fine; a confirmed one can't be cancelled.
func (s *Service) Cancel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.res[id]
	if !ok {
		return ErrNotFound
	}
	if r.State == Confirmed {
		return ErrConfirmed
	}
	r.State = Cancelled
	return nil
}

// Get returns a reservation.
func (s *Service) Get(id string) (Reservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.res[id]
	if !ok {
		return Reservation{}, ErrNotFound
	}
	s.expireLocked(r, time.Now())
	return *r, nil
}

// Item returns a SKU's stock.
func (s *Service) Item(sku string) (Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stock, ok := s.stock[sku]
	if !ok {
		return Item{}, ErrUnknownSKU
	}
	held := s.reservedLocked(sku, time.Now())
	return Item{SKU: sku, Stock: stock, Reserved: held, Available: stock - held}, nil
}

// Sweep forgets reservations that ended more than keep ago, so memory
// doesn't grow forever. Run it on a ticker.
func (s *Service) Sweep(keep time.Duration) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	n := 0
	for id, r := range s.res {
		s.expireLocked(r, now)
		if r.State != Held && now.Sub(r.ExpiresAt) > keep {
			delete(s.res, id)
			n++
		}
	}
	for k, id := range s.idem {
		if _, ok := s.res[id]; !ok {
			delete(s.idem, k)
		}
	}
	return n
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails on supported platforms
	return "rsv_" + hex.EncodeToString(b[:])
}
