package http

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/claudioed/customer-ordering/internal/adapters/httpobs"

	"github.com/claudioed/customer-ordering/internal/application/errdesc"
	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/usecases"
)

// promiseRetryAfter is the Retry-After (seconds) of a 503 delivery-promise-unavailable.
const promiseRetryAfter = "5"

// maxBodyBytes bounds a request body; every body here is a few KiB.
const maxBodyBytes = 64 << 10

type statusBody struct {
	Status string `json:"status"`
}

// problemDetail is the RFC 9457 application/problem+json body.
type problemDetail struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail"`
	Instance string `json:"instance"`
	// RequotedOffers is present for offer-not-quotable only.
	RequotedOffers []requotedOfferDTO `json:"requotedOffers,omitempty"`
}

// writeJSON encodes v as the response body with the given status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// decodeJSON strictly decodes r's body into dest: unknown fields, trailing
// data, an empty body and malformed JSON are errMalformedRequest.
func decodeJSON(r *http.Request, dest any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil {
		return fmt.Errorf("%w: %w", errMalformedRequest, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing data after the JSON body", errMalformedRequest)
	}
	return nil
}

// writeError writes err as its RFC 9457 problem. An unmapped error is a 500
// whose detail never leaks the internal message (it is logged instead).
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	e := entryFor(err)
	p := e.p
	markReplay(w, e.replay)
	if errors.Is(err, ports.ErrPromiseUnavailable) {
		// The shopper retries with the same Idempotency-Key (ADR 0019, 0020).
		w.Header().Set("Retry-After", promiseRetryAfter)
	}
	detail := err.Error()
	if p == internalProblem {
		slog.ErrorContext(r.Context(), "request failed", "error", sanitizeLog(errdesc.Safe(err)), "method", logReplacer.Replace(r.Method), "route", httpobs.RoutePattern(r))
		detail = "an unexpected error occurred"
	}
	body := problemBody(r, p, detail)
	var rq *usecases.RequoteRequiredError
	if errors.As(err, &rq) {
		body.RequotedOffers = requotedOffersDTO(rq.Offers)
	}
	writeBody(w, p.status, body)
}

// WriteError is writeError for the tests of the Idempotency-Key middleware over a
// real store: it answers err as its problem, so the replay class of the problem
// marks the capturing writer the way a handler's answer does.
func WriteError(w http.ResponseWriter, r *http.Request, err error) { writeError(w, r, err) }

// writeProblem writes p with an explicit detail.
func writeProblem(w http.ResponseWriter, r *http.Request, p problem, detail string) {
	writeBody(w, p.status, problemBody(r, p, detail))
}

func problemBody(r *http.Request, p problem, detail string) problemDetail {
	return problemDetail{Type: problemBase + p.slug, Title: p.title, Status: p.status, Detail: detail, Instance: r.URL.EscapedPath()}
}

func writeBody(w http.ResponseWriter, status int, body problemDetail) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
