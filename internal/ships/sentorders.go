package ships

import (
	"net/http"

	"github.com/jbuffin/admiral/internal/launcher"
)

var errSentOrders = &launcher.Error{Status: http.StatusNotImplemented, Msg: "not implemented"}

// ResolveOrder reads an order of this station's own sources without holding it.
func (s *Service) ResolveOrder(source, id string) (launcher.SentOrder, *launcher.Error) {
	return launcher.SentOrder{}, errSentOrders
}

// ClaimOrder resolves an order and holds it for a launch on another station.
func (s *Service) ClaimOrder(ask launcher.OrderAsk) (launcher.OrderClaim, *launcher.Error) {
	return launcher.OrderClaim{}, errSentOrders
}
