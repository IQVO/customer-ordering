package memory

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/claudioed/customer-ordering/internal/application/ports"
	"github.com/claudioed/customer-ordering/internal/application/promising"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
	"github.com/claudioed/customer-ordering/internal/domain/shopper"
)

// Clock is a settable ports.Clock.
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

// NewClock returns a clock reading t.
func NewClock(t time.Time) *Clock { return &Clock{now: t} }

// Now returns the current reading.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Set moves the clock to t.
func (c *Clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

// Advance moves the clock forward by d.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// SequentialIDs is a ports.IDGenerator minting shopper-1, shopper-2, ...,
// address-1, address-2, ... for registration-time addresses and deriving order
// ids as "order-<key>" and added-address ids as "address-<shopperID>:<key>"
// (the key is made of valid id characters in tests).
type SequentialIDs struct {
	mu        sync.Mutex
	shoppers  int
	addresses int
}

// NewShopperID returns the next shopper id.
func (g *SequentialIDs) NewShopperID() shopper.ID {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.shoppers++
	return shopper.ID(fmt.Sprintf("shopper-%d", g.shoppers))
}

// NewAddressID returns the next registration-time address id.
func (g *SequentialIDs) NewAddressID() shopper.AddressID {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.addresses++
	return shopper.AddressID(fmt.Sprintf("address-%d", g.addresses))
}

// AddressIDFor returns "address-<shopperID>:<key>": the same (shopper, key)
// always yields the same id, like the production UUID v5 derivation.
func (g *SequentialIDs) AddressIDFor(id shopper.ID, key string) shopper.AddressID {
	return shopper.AddressID("address-" + string(id) + ":" + key)
}

// OrderIDFor returns "order-" plus the key.
func (g *SequentialIDs) OrderIDFor(key string) customerorder.ID {
	return customerorder.ID("order-" + key)
}

// ConfirmCall records one ConfirmPromise call.
type ConfirmCall struct {
	PromiseID string
	OrderID   string
	GroupNo   int
}

// CancelCall records one CancelPromise call.
type CancelCall = ConfirmCall

// QuoteCall records one QuoteOffers call.
type QuoteCall struct {
	Prefix        string
	PickupPointID string
	Lines         []promising.Line
}

// PromiseGateway is a scripted ports.PromiseGateway. An offer id with no
// scripted terms is not quotable. All fields are read under the mutex by the
// methods; set them before the use case runs.
type PromiseGateway struct {
	mu sync.Mutex
	// Terms is what MakePromise returns per offer id.
	Terms map[string]promising.Terms
	// MakeErr makes MakePromise fail per offer id.
	MakeErr map[string]error
	// ConfirmErr makes ConfirmPromise fail per promise id.
	ConfirmErr map[string]error
	// CancelErr makes CancelPromise fail per promise id.
	CancelErr map[string]error
	// OnConfirm, when set, runs inside every ConfirmPromise call (tests cancel
	// the request context with it).
	OnConfirm func(promiseID string)
	// CancelCtxErr is the ctx.Err() CancelPromise saw on its last call.
	CancelCtxErr error
	// Offers is what QuoteOffers returns; QuoteErr makes it fail.
	Offers   []promising.Offer
	QuoteErr error
	// Days is what LaterDays returns per promise id; DaysErr makes it fail.
	Days    map[string][]promising.LaterDay
	DaysErr error

	made      []promising.MakeRequest
	confirmed []ConfirmCall
	cancelled []CancelCall
	quoted    []QuoteCall
}

var _ ports.PromiseGateway = (*PromiseGateway)(nil)

// NewPromiseGateway returns a gateway with nothing scripted.
func NewPromiseGateway() *PromiseGateway {
	return &PromiseGateway{Terms: map[string]promising.Terms{}, MakeErr: map[string]error{}, ConfirmErr: map[string]error{}, CancelErr: map[string]error{}}
}

// QuoteOffers implements ports.PromiseGateway.
func (g *PromiseGateway) QuoteOffers(_ context.Context, destination promising.Destination, lines []promising.Line) ([]promising.Offer, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.quoted = append(g.quoted, QuoteCall{Prefix: destination.PostalPrefix, PickupPointID: destination.PickupPointID, Lines: append([]promising.Line(nil), lines...)})
	if g.QuoteErr != nil {
		return nil, g.QuoteErr
	}
	return append([]promising.Offer(nil), g.Offers...), nil
}

// MakePromise implements ports.PromiseGateway.
func (g *PromiseGateway) MakePromise(_ context.Context, req promising.MakeRequest) (promising.Terms, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.made = append(g.made, req)
	if err := g.MakeErr[req.OfferID]; err != nil {
		return promising.Terms{}, err
	}
	t, ok := g.Terms[req.OfferID]
	if !ok {
		return promising.Terms{}, fmt.Errorf("offer %s: %w", req.OfferID, ports.ErrPromiseOfferNotQuotable)
	}
	return t, nil
}

// ConfirmPromise implements ports.PromiseGateway.
func (g *PromiseGateway) ConfirmPromise(_ context.Context, promiseID, orderID string, groupNo int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.OnConfirm != nil {
		g.OnConfirm(promiseID)
	}
	g.confirmed = append(g.confirmed, ConfirmCall{PromiseID: promiseID, OrderID: orderID, GroupNo: groupNo})
	return g.ConfirmErr[promiseID]
}

// CancelPromise implements ports.PromiseGateway.
func (g *PromiseGateway) CancelPromise(ctx context.Context, promiseID, orderID string, groupNo int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.CancelCtxErr = ctx.Err()
	g.cancelled = append(g.cancelled, CancelCall{PromiseID: promiseID, OrderID: orderID, GroupNo: groupNo})
	return g.CancelErr[promiseID]
}

// LaterDays implements ports.LaterDaysReader.
func (g *PromiseGateway) LaterDays(_ context.Context, promiseID string) ([]promising.LaterDay, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.DaysErr != nil {
		return nil, g.DaysErr
	}
	return append([]promising.LaterDay{}, g.Days[promiseID]...), nil
}

// Cancelled returns the CancelPromise calls in order.
func (g *PromiseGateway) Cancelled() []CancelCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]CancelCall(nil), g.cancelled...)
}

// Made returns the MakePromise calls in order.
func (g *PromiseGateway) Made() []promising.MakeRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]promising.MakeRequest(nil), g.made...)
}

// Confirmed returns the ConfirmPromise calls in order.
func (g *PromiseGateway) Confirmed() []ConfirmCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]ConfirmCall(nil), g.confirmed...)
}

// Quoted returns the QuoteOffers calls in order.
func (g *PromiseGateway) Quoted() []QuoteCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]QuoteCall(nil), g.quoted...)
}
