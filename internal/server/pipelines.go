package server

import (
	"context"
	"net/http"

	"github.com/ContainerSolutions/factory/internal/apiserver/gen"
)

// ListPipelineSummaries implements gen.StrictServerInterface. A stub until CAT-H-3 computes the
// pipelines' activity from the store.
func (s *Server) ListPipelineSummaries(context.Context, gen.ListPipelineSummariesRequestObject) (gen.ListPipelineSummariesResponseObject, error) {
	return nil, problemf(http.StatusNotImplemented, CodeNotImplemented, "the pipelines' activity is not served yet")
}

// GetPipelineSummary implements gen.StrictServerInterface. A stub until CAT-H-3.
func (s *Server) GetPipelineSummary(context.Context, gen.GetPipelineSummaryRequestObject) (gen.GetPipelineSummaryResponseObject, error) {
	return nil, problemf(http.StatusNotImplemented, CodeNotImplemented, "a pipeline's activity is not served yet")
}
