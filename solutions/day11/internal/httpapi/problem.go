package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"example.com/payd/internal/idempotency"
	"example.com/payd/internal/ledger"
	"example.com/payd/internal/merchant"
	"example.com/payd/internal/money"
	"example.com/payd/internal/payment"
)

// problem is an RFC 9457 problem details body.
type problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
}

const problemBase = "https://payd.example/problems/"

func writeProblem(w http.ResponseWriter, r *http.Request, status int, slug, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem{
		Type: problemBase + slug, Title: title, Status: status, Detail: detail, Instance: r.URL.Path,
	})
}

func isUnauthorized(err error) bool { return errors.Is(err, merchant.ErrUnauthorized) }

// writeError maps domain errors to HTTP. This is the only place that knows
// both vocabularies; everything below it returns plain Go errors.
func writeError(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	switch {
	case errors.Is(err, errBadRequest),
		errors.Is(err, money.ErrSyntax),
		errors.Is(err, money.ErrUnknownCurrency),
		errors.Is(err, payment.ErrInvalidAmount):
		writeProblem(w, r, http.StatusBadRequest, "invalid-request", "Invalid request", err.Error())
	case errors.Is(err, errTooLarge):
		writeProblem(w, r, http.StatusRequestEntityTooLarge, "too-large", "Request body too large", "")
	case errors.Is(err, payment.ErrNotFound):
		writeProblem(w, r, http.StatusNotFound, "not-found", "Payment not found", "")
	case errors.Is(err, payment.ErrInvalidTransition):
		writeProblem(w, r, http.StatusConflict, "invalid-transition", "Payment can't make that transition", err.Error())
	case errors.Is(err, payment.ErrConflict):
		writeProblem(w, r, http.StatusConflict, "conflict",
			"The payment changed while this request ran; fetch it and decide again", "")
	case errors.Is(err, idempotency.ErrInFlight):
		writeProblem(w, r, http.StatusConflict, "idempotency-in-flight",
			"A request with this Idempotency-Key is still in progress", "")
	case errors.Is(err, idempotency.ErrKeyMismatch):
		writeProblem(w, r, http.StatusUnprocessableEntity, "idempotency-mismatch",
			"Idempotency-Key was already used for a different request", "")
	case errors.Is(err, ledger.ErrInsufficientFunds):
		writeProblem(w, r, http.StatusUnprocessableEntity, "insufficient-funds", "Balance too low for this payout", "")
	case errors.Is(err, payment.ErrOutcomeUnknown):
		writeProblem(w, r, http.StatusGatewayTimeout, "acquirer-timeout",
			"The bank didn't answer in time; retry with the same Idempotency-Key", "")
	case errors.Is(err, payment.ErrAcquirerUnavailable):
		w.Header().Set("Retry-After", "1")
		writeProblem(w, r, http.StatusServiceUnavailable, "acquirer-unavailable",
			"No bank is available; retry with the same Idempotency-Key", "")
	default:
		// Log the full error chain once, here; show the client nothing internal.
		log.ErrorContext(r.Context(), "request failed", slog.Any("error", err),
			slog.String("request_id", RequestIDFrom(r.Context())))
		writeProblem(w, r, http.StatusInternalServerError, "internal", "Internal error", "")
	}
}
