// Package deliverypromise is the outbound HTTP client of delivery-promise, the
// only synchronous in-organization call customer-ordering makes (the model's
// sync_calls QuoteDeliveryOffers and MakePromise, plus ConfirmPromise, E7, and
// the compensating CancelPromise). It
// restates the four routes it uses and nothing else; the DTOs here are not
// shared with the service.
package deliverypromise

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/claudioed/customer-ordering/internal/adapters/decodeerr"
	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/promising"
	"github.com/claudioed/customer-ordering/internal/domain/shared"
)

// DefaultTimeout bounds one call; a slower delivery-promise is unavailable.
const DefaultTimeout = 5 * time.Second

// maxResponseBytes bounds what the client reads of one response.
const maxResponseBytes = 1 << 20

// Gateway implements ports.PromiseGateway over HTTP.
type Gateway struct {
	base   string
	client *http.Client
	retry  retryPolicy
}

var _ ports.PromiseGateway = (*Gateway)(nil)

// New builds a Gateway for the delivery-promise base URL (no trailing slash
// needed). A nil client gets one with DefaultTimeout. Without WithRetries a
// call is a single attempt; see retry.go for the bounded retry (ADR 0020).
func New(baseURL string, client *http.Client, opts ...Option) *Gateway {
	if client == nil {
		client = &http.Client{Timeout: DefaultTimeout}
	}
	g := &Gateway{base: strings.TrimRight(baseURL, "/"), client: traced(client), retry: defaultRetryPolicy()}
	for _, o := range opts {
		o(g)
	}
	return g
}

type lineDTO struct {
	CatalogItemID string `json:"catalogItemId"`
	Quantity      int    `json:"quantity"`
}

func linesDTO(in []promising.Line) []lineDTO {
	out := make([]lineDTO, len(in))
	for i, l := range in {
		out[i] = lineDTO(l)
	}
	return out
}

type windowDTO struct {
	Earliest time.Time `json:"earliest"`
	Latest   time.Time `json:"latest"`
	TimeZone string    `json:"timeZone"`
}

// zone keeps the optional IANA name delivery-promise sent (ADR 0009). An
// absent or malformed name is unknown (empty): the window is still shown, in
// UTC, rather than failing a checkout over a display hint.
func zone(name string) string {
	if shared.ValidTimeZone(name) {
		return name
	}
	return ""
}

// optionalBool decodes an optional boolean tolerantly: absent, null or any
// non-boolean is unknown (nil), a boolean is kept, false included.
func optionalBool(raw json.RawMessage) *bool {
	var v *bool
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return v
}

type offerDTO struct {
	OfferID   string    `json:"offerId"`
	State     string    `json:"state"`
	Tier      string    `json:"tier"`
	Window    windowDTO `json:"window"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type quoteResponse struct {
	Offers []offerDTO `json:"offers"`
}

type promiseDTO struct {
	PromiseID               string `json:"promiseId"`
	DestinationPostalPrefix string `json:"destinationPostalPrefix"`
	// PickupPointID is read tolerantly (ADR 0016): the point the promise was
	// quoted against when delivery-promise names it, empty when it does not.
	PickupPointID string `json:"pickupPointId"`
	Terms         struct {
		Tier              string    `json:"tier"`
		ShipBy            time.Time `json:"shipBy"`
		DeliverByEarliest time.Time `json:"deliverByEarliest"`
		DeliverByLatest   time.Time `json:"deliverByLatest"`
		TimeZone          string    `json:"timeZone"`
		// Eligible is read tolerantly (see optionalBool): a value that is not a
		// boolean is unknown, it never fails the checkout (ADR 0013).
		Eligible json.RawMessage `json:"consolidationEligible"`
	} `json:"terms"`
	WitnessPath struct {
		NodeID string `json:"nodeId"`
	} `json:"witnessPath"`
}

type problemDTO struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// QuoteOffers implements ports.PromiseGateway: POST /delivery-quotes. Only
// QUOTED offers are returned. A quote is a pure computation with no natural
// key, so every call is its own logical submit and mints a fresh
// Idempotency-Key (REST guideline 5.1). The destination is the pickup point
// for a pickup checkout (ADR 0016): delivery-promise takes exactly one of
// destinationPostalPrefix and pickupPointId.
func (g *Gateway) QuoteOffers(ctx context.Context, destination promising.Destination, lines []promising.Line) ([]promising.Offer, error) {
	var resp quoteResponse
	body := map[string]any{"lines": linesDTO(lines)}
	if destination.Pickup() {
		body["pickupPointId"] = destination.PickupPointID
	} else {
		body["destinationPostalPrefix"] = destination.PostalPrefix
	}
	if err := g.postWithRetry(ctx, "quote", "/delivery-quotes", uuid.NewString(), body, &resp); err != nil {
		return nil, err
	}
	out := make([]promising.Offer, 0, len(resp.Offers))
	for _, o := range resp.Offers {
		if o.State != "" && o.State != "QUOTED" {
			continue
		}
		out = append(out, promising.Offer{
			OfferID: o.OfferID, Tier: o.Tier, DeliverByEarliest: o.Window.Earliest.UTC(), DeliverByLatest: o.Window.Latest.UTC(),
			TimeZone: zone(o.Window.TimeZone), ExpiresAt: o.ExpiresAt.UTC(),
		})
	}
	return out, nil
}

// MakePromise implements ports.PromiseGateway: POST /promises with the
// Idempotency-Key "<orderId>:<groupNo>", so a retried checkout re-uses the promise.
func (g *Gateway) MakePromise(ctx context.Context, req promising.MakeRequest) (promising.Terms, error) {
	var p promiseDTO
	key := fmt.Sprintf("%s:%d", req.OrderID, req.GroupNo)
	if err := g.postWithRetry(ctx, "make", "/promises", key, map[string]any{"offerId": req.OfferID, "lines": linesDTO(req.Lines)}, &p); err != nil {
		return promising.Terms{}, err
	}
	if p.PromiseID == "" {
		return promising.Terms{}, fmt.Errorf("%w: the promise has no promiseId", ports.ErrPromiseUnavailable)
	}
	return promising.Terms{
		PromiseID: p.PromiseID, Tier: p.Terms.Tier, WitnessNodeID: p.WitnessPath.NodeID, ShipBy: p.Terms.ShipBy.UTC(),
		DeliverByEarliest: p.Terms.DeliverByEarliest.UTC(), DeliverByLatest: p.Terms.DeliverByLatest.UTC(), TimeZone: zone(p.Terms.TimeZone),
		DestinationPostalPrefix: p.DestinationPostalPrefix, PickupPointID: p.PickupPointID, ConsolidationEligible: optionalBool(p.Terms.Eligible),
	}, nil
}

// ConfirmPromise implements ports.PromiseGateway: POST /promises/{id}/confirmations
// with {orderId, groupNo} and the Idempotency-Key "<orderId>:<groupNo>:confirm".
func (g *Gateway) ConfirmPromise(ctx context.Context, promiseID, orderID string, groupNo int) error {
	key := fmt.Sprintf("%s:%d:confirm", orderID, groupNo)
	return g.postWithRetry(ctx, "confirm", "/promises/"+url.PathEscape(promiseID)+"/confirmations", key, map[string]any{"orderId": orderID, "groupNo": groupNo}, nil)
}

// CancelPromise implements ports.PromiseGateway: POST /promises/{id}/cancellations
// with no body and the Idempotency-Key "<orderId>:<groupNo>:cancel". 200 (also
// for a promise that is already CANCELLED) is success; 404 not-found and 409
// illegal-transition (not CONFIRMED or AT_RISK: PROVISIONAL, KEPT, BROKEN,
// RELEASED) are ports.ErrPromiseNotCancellable.
func (g *Gateway) CancelPromise(ctx context.Context, promiseID, orderID string, groupNo int) error {
	key := fmt.Sprintf("%s:%d:cancel", orderID, groupNo)
	err := g.post(ctx, "/promises/"+url.PathEscape(promiseID)+"/cancellations", key, nil, nil)
	if errors.Is(err, ports.ErrPromiseOfferNotQuotable) {
		return fmt.Errorf("%w: %w", ports.ErrPromiseNotCancellable, err)
	}
	return err
}

// post sends one JSON POST (no body when body is nil) and maps the answer: 2xx
// decodes into out (when non-nil); 404, 409 and 422 are the typed refusals of
// mapRefusal; any other 4xx is ports.ErrPromiseContract; anything else, a
// transport error or a timeout is ports.ErrPromiseUnavailable. The answers
// worth another attempt come back as a *callError (retry.go).
func (g *Gateway) post(ctx context.Context, path, idempotencyKey string, body, out any) error {
	return g.send(ctx, http.MethodPost, path, idempotencyKey, body, out)
}

// send is post for any method.
func (g *Gateway) send(ctx context.Context, method, path, idempotencyKey string, body, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request to delivery-promise: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.base+path, reader)
	if err != nil {
		return fmt.Errorf("build request to delivery-promise: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, application/problem+json")
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return &callError{err: fmt.Errorf("%w: %w", ports.ErrPromiseUnavailable, err), retry: true, reason: transportReason(err)}
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("%w: read response: %w", ports.ErrPromiseUnavailable, err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(payload, out); err != nil {
			return fmt.Errorf("%w: undecodable response: %w", ports.ErrPromiseUnavailable, decodeerr.Describe(err))
		}
		return nil
	}
	err = mapRefusal(resp.StatusCode, payload)
	if retryableStatus(resp.StatusCode) {
		return &callError{err: err, retry: true, reason: "http-" + strconv.Itoa(resp.StatusCode), after: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	return err
}

// mapRefusal turns a non-2xx answer into the typed error of the port. The
// problem slug (the last segment of `type`) tells the 409/422 flavours apart.
// A 4xx the contract does not know (400, 401, 403, 405, ...) is
// ports.ErrPromiseContract, so a bug of ours is not mistaken for an outage.
func mapRefusal(status int, payload []byte) error {
	var p problemDTO
	_ = json.Unmarshal(payload, &p)
	slug := p.Type[strings.LastIndex(p.Type, "/")+1:]
	detail := p.Detail
	if detail == "" {
		detail = p.Title
	}
	switch {
	case status == http.StatusConflict && slug == "promise-capacity-exhausted":
		return refused(ports.ErrPromiseCapacityExhausted, "", detail)
	case status == http.StatusConflict && slug == "book-closed":
		return refused(ports.ErrPromiseBookClosed, "", detail)
	case status == http.StatusUnprocessableEntity && slug == "group-spans-nodes":
		return refused(ports.ErrPromiseGroupSpansNodes, "", detail)
	case status == http.StatusNotFound || status == http.StatusConflict || status == http.StatusUnprocessableEntity:
		return refused(ports.ErrPromiseOfferNotQuotable, strconv.Itoa(status), detail)
	}
	if status >= 400 && status < 500 && status != http.StatusTooManyRequests {
		return refused(ports.ErrPromiseContract, "status "+strconv.Itoa(status), detail)
	}
	return fmt.Errorf("%w: status %d", ports.ErrPromiseUnavailable, status)
}

// refusal is a non-2xx answer. detail is delivery-promise's own problem text,
// which may quote what was sent: it reaches the client through Error(), but
// logs and spans describe the error with Redacted().
type refusal struct {
	kind           error
	status, detail string
}

func refused(kind error, status, detail string) error {
	return &refusal{kind: kind, status: status, detail: detail}
}

func (r *refusal) Error() string {
	text := r.Redacted() + ": " + r.detail
	if r.status != "" {
		text = r.Redacted() + " " + r.detail
	}
	return text
}

// Redacted is Error() without the upstream text.
func (r *refusal) Redacted() string {
	if r.status == "" {
		return r.kind.Error()
	}
	return r.kind.Error() + ": " + r.status
}

func (r *refusal) Unwrap() error { return r.kind }
