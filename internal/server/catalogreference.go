package server

import (
	"context"
	"net/http"

	"github.com/ContainerSolutions/factory/internal/apiserver/gen"
)

// GetCatalogReference implements gen.StrictServerInterface. A stub until CAT-B-2 builds the
// reference from the schemas, the CEL environment and the code table.
func (s *Server) GetCatalogReference(context.Context, gen.GetCatalogReferenceRequestObject) (gen.GetCatalogReferenceResponseObject, error) {
	return nil, problemf(http.StatusNotImplemented, CodeNotImplemented, "the catalog reference is not served yet")
}
