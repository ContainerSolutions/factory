package server

import (
	"context"
	"net/http"

	"github.com/ContainerSolutions/factory/internal/apiserver/gen"
)

// GetEventFixture implements gen.StrictServerInterface. A stub until CAT-AC-6 records the work
// item view each event is evaluated against.
func (s *Server) GetEventFixture(context.Context, gen.GetEventFixtureRequestObject) (gen.GetEventFixtureResponseObject, error) {
	return nil, problemf(http.StatusNotImplemented, CodeNotImplemented, "event fixtures are not served yet")
}
