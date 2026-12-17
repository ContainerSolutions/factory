package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/ContainerSolutions/factory/internal/apiserver/gen"
	"github.com/ContainerSolutions/factory/internal/catalog"
)

// reference is the catalog reference in the API's shape, built once: it depends on the
// binary, not on the loaded catalog. The catalog types carry the API's JSON shape, so it goes
// through JSON. Handlers only read it.
var reference = sync.OnceValues(func() (gen.CatalogReference, error) {
	ref, err := catalog.BuildReference()
	if err != nil {
		return gen.CatalogReference{}, fmt.Errorf("build the catalog reference: %w", err)
	}
	b, err := json.Marshal(ref)
	if err != nil {
		return gen.CatalogReference{}, fmt.Errorf("encode the catalog reference: %w", err)
	}
	var out gen.CatalogReference
	if err := json.Unmarshal(b, &out); err != nil {
		return gen.CatalogReference{}, fmt.Errorf("encode the catalog reference: %w", err)
	}
	return out, nil
})

// GetCatalogReference implements gen.StrictServerInterface: the catalog language as this
// binary knows it (catalog.BuildReference), whatever catalog is loaded.
func (s *Server) GetCatalogReference(context.Context, gen.GetCatalogReferenceRequestObject) (gen.GetCatalogReferenceResponseObject, error) {
	ref, err := reference()
	if err != nil {
		return nil, err
	}
	return gen.GetCatalogReference200JSONResponse(ref), nil
}
