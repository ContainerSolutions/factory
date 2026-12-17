package server

import (
	"context"
	"net/http"

	"github.com/ContainerSolutions/factory/internal/apiserver/gen"
)

// ListCatalogPipelines implements gen.StrictServerInterface. A stub until CAT-T1-3 serves the
// loaded catalog's pipelines.
func (s *Server) ListCatalogPipelines(context.Context, gen.ListCatalogPipelinesRequestObject) (gen.ListCatalogPipelinesResponseObject, error) {
	return nil, problemf(http.StatusNotImplemented, CodeNotImplemented, "the catalog's pipelines are not served yet")
}

// ValidateCatalog implements gen.StrictServerInterface. A stub until CAT-T1-3 validates
// catalog drafts.
func (s *Server) ValidateCatalog(context.Context, gen.ValidateCatalogRequestObject) (gen.ValidateCatalogResponseObject, error) {
	return nil, problemf(http.StatusNotImplemented, CodeNotImplemented, "validating catalog drafts is not implemented yet")
}
