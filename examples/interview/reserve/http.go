package reserve

import (
	"encoding/json"
	"errors"
	"net/http"
)

// Handler returns the HTTP API:
//
//	GET    /items/{sku}                  -> 200 Item, 404
//	POST   /reservations                 {"sku","quantity"} -> 201 Reservation, 400, 404, 409
//	GET    /reservations/{id}            -> 200 Reservation, 404
//	POST   /reservations/{id}/confirm    -> 200 Reservation, 404, 410
//	DELETE /reservations/{id}            -> 204, 404, 409
//
// POST /reservations honours an Idempotency-Key header. Errors are
// {"error": "..."} with the status above.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /items/{sku}", func(w http.ResponseWriter, r *http.Request) {
		it, err := s.Item(r.PathValue("sku"))
		reply(w, http.StatusOK, it, err)
	})
	mux.HandleFunc("POST /reservations", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SKU      string `json:"sku"`
			Quantity int    `json:"quantity"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil || req.SKU == "" {
			writeError(w, http.StatusBadRequest, "body must be {\"sku\": string, \"quantity\": int}")
			return
		}
		res, err := s.Reserve(req.SKU, req.Quantity, r.Header.Get("Idempotency-Key"))
		reply(w, http.StatusCreated, res, err)
	})
	mux.HandleFunc("GET /reservations/{id}", func(w http.ResponseWriter, r *http.Request) {
		res, err := s.Get(r.PathValue("id"))
		reply(w, http.StatusOK, res, err)
	})
	mux.HandleFunc("POST /reservations/{id}/confirm", func(w http.ResponseWriter, r *http.Request) {
		res, err := s.Confirm(r.PathValue("id"))
		reply(w, http.StatusOK, res, err)
	})
	mux.HandleFunc("DELETE /reservations/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Cancel(r.PathValue("id")); err != nil {
			reply(w, 0, nil, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

// reply maps domain errors to statuses in one place.
func reply(w http.ResponseWriter, status int, body any, err error) {
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	case errors.Is(err, ErrUnknownSKU), errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrOutOfStock), errors.Is(err, ErrConfirmed):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrExpired):
		writeError(w, http.StatusGone, err.Error())
	default: // bad quantity, a reused idempotency key
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
