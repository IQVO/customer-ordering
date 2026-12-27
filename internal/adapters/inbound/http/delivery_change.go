package http

import (
	"net/http"

	"github.com/claudioed/customer-ordering/internal/application/usecases"
	"github.com/claudioed/customer-ordering/internal/application/views"
	"github.com/claudioed/customer-ordering/internal/domain/customerorder"
)

type deliveryChangeRequest struct {
	GroupNo     int    `json:"groupNo"`
	Kind        string `json:"kind"`
	DeliveryDay string `json:"deliveryDay"`
	HoldDays    int    `json:"holdDays"`
}

type deliveryChangeDTO struct {
	ChangeID      string `json:"changeId"`
	OrderID       string `json:"orderId"`
	GroupNo       int    `json:"groupNo"`
	Kind          string `json:"kind"`
	NotBeforeDate string `json:"notBeforeDate"`
	State         string `json:"state"`
	Reason        string `json:"reason,omitempty"`
}

type laterDayDTO struct {
	DeliveryDay string `json:"deliveryDay"`
	WindowStart string `json:"windowStart"`
	WindowEnd   string `json:"windowEnd"`
	TimeZone    string `json:"timeZone,omitempty"`
}

type deliveryChangeGroupDTO struct {
	GroupNo  int                `json:"groupNo"`
	Eligible bool               `json:"eligible"`
	Reason   string             `json:"reason,omitempty"`
	Days     []laterDayDTO      `json:"days"`
	Change   *deliveryChangeDTO `json:"change,omitempty"`
}

type deliveryChangeOptionsDTO struct {
	OrderID string                   `json:"orderId"`
	Groups  []deliveryChangeGroupDTO `json:"groups"`
}

func deliveryChangeOut(v views.DeliveryChange) deliveryChangeDTO { return deliveryChangeDTO(v) }

func deliveryChangeOptionsOut(v views.DeliveryChangeOptions) deliveryChangeOptionsDTO {
	out := deliveryChangeOptionsDTO{OrderID: v.OrderID, Groups: make([]deliveryChangeGroupDTO, 0, len(v.Groups))}
	for _, g := range v.Groups {
		dto := deliveryChangeGroupDTO{GroupNo: g.GroupNo, Eligible: g.Eligible, Reason: g.Reason, Days: make([]laterDayDTO, 0, len(g.Days))}
		for _, d := range g.Days {
			dto.Days = append(dto.Days, laterDayDTO(d))
		}
		if g.Change != nil {
			c := deliveryChangeOut(*g.Change)
			dto.Change = &c
		}
		out.Groups = append(out.Groups, dto)
	}
	return out
}

func (s *Server) handleDeliveryChangeOptions(w http.ResponseWriter, r *http.Request) {
	id, ok := orderIDParam(w, r)
	if !ok {
		return
	}
	view, err := s.DeliveryChangeOptions.Execute(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, deliveryChangeOptionsOut(view))
}

// handleRequestDeliveryChange answers 202: last-mile-delivery decides later.
func (s *Server) handleRequestDeliveryChange(w http.ResponseWriter, r *http.Request) {
	id, ok := orderIDParam(w, r)
	if !ok {
		return
	}
	var req deliveryChangeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	view, err := s.RequestDeliveryChange.Execute(r.Context(), usecases.RequestDeliveryChangeInput{
		OrderID: id, GroupNo: req.GroupNo, Kind: customerorder.DeliveryChangeKind(req.Kind), DeliveryDay: req.DeliveryDay, HoldDays: req.HoldDays,
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, deliveryChangeOut(view))
}
