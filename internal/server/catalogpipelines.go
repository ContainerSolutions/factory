package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"

	"github.com/ContainerSolutions/factory/internal/apiserver/gen"
	"github.com/ContainerSolutions/factory/internal/catalog"
)

// ListCatalogPipelines implements gen.StrictServerInterface: each RuleSet of the loaded
// catalog as a pipeline (catalog.Pipelines), read from the snapshot on every call.
func (s *Server) ListCatalogPipelines(context.Context, gen.ListCatalogPipelinesRequestObject) (gen.ListCatalogPipelinesResponseObject, error) {
	cat, err := s.catalog()
	if err != nil {
		return nil, err
	}
	items, err := pipelines(cat)
	if err != nil {
		return nil, err
	}
	return gen.ListCatalogPipelines200JSONResponse{Sha: cat.SHA, Items: items}, nil
}

// The contract's bounds on validateCatalog's drafts (CatalogValidateRequest, CatalogDraft).
const (
	maxDrafts     = 32
	maxDraftBytes = 256 << 10
)

// ValidateCatalog implements gen.StrictServerInterface: the drafts laid over the loaded
// snapshot's files (catalog.Overlay), validated as factory validate does, with the pipelines
// of the result when it has no errors. Nothing is stored: the catalog only changes in git.
func (s *Server) ValidateCatalog(_ context.Context, req gen.ValidateCatalogRequestObject) (gen.ValidateCatalogResponseObject, error) {
	cat, err := s.catalog()
	if err != nil {
		return nil, err
	}
	drafts, err := draftFiles(cat, req.Body.Documents, "documents")
	if err != nil {
		return nil, err
	}
	// The options factory serve loads its catalog with (the defaults), so a draft validates
	// as the dispatcher would load it.
	next, errs := catalog.LoadDir(catalog.Overlay(cat.Files, drafts), catalog.Options{})
	out := gen.CatalogValidation{Sha: cat.SHA, Valid: next != nil, Diagnostics: []gen.CatalogDiagnostic{}, Pipelines: []gen.CatalogPipeline{}}
	for _, e := range errs {
		if e.Severity == catalog.SeverityError {
			out.Errors++
		} else {
			out.Warnings++
		}
		out.Diagnostics = append(out.Diagnostics, catalogDiagnostic(e))
	}
	if next != nil {
		if out.Pipelines, err = pipelines(next); err != nil {
			return nil, err
		}
	}
	return gen.ValidateCatalog200JSONResponse(out), nil
}

// draftFiles checks a request's drafts (field names them in errors) and returns them by path:
// 1 to maxDrafts, each a YAML object file (objectFilePath, the loader's catalog.IsObjectFile)
// of at most maxDraftBytes, each path once, and none under a file of the catalog or another
// draft. validateCatalog and dryRunCatalog take the same drafts.
func draftFiles(cat *catalog.Catalog, docs []gen.CatalogDraft, field string) (map[string][]byte, error) {
	if len(docs) == 0 || len(docs) > maxDrafts {
		return nil, &apiError{status: http.StatusBadRequest, code: CodeInvalid, detail: "invalid drafts",
			fields: []gen.FieldError{{Field: field, Message: fmt.Sprintf("1 to %d drafts", maxDrafts)}}}
	}
	drafts := make(map[string][]byte, len(docs))
	var fields []gen.FieldError
	for i, d := range docs {
		at := fmt.Sprintf("%s[%d].path", field, i)
		switch _, dup := drafts[d.Path]; {
		case len(d.Yaml) > maxDraftBytes:
			fields = append(fields, gen.FieldError{Field: fmt.Sprintf("%s[%d].yaml", field, i), Message: fmt.Sprintf("over %d bytes", maxDraftBytes)})
		case !objectFilePath(d.Path):
			fields = append(fields, gen.FieldError{Field: at, Message: "not a YAML file of catalog objects (.yaml or .yml, not under prompts/, schemas/ or testdata/)"})
		case dup:
			fields = append(fields, gen.FieldError{Field: at, Message: "the same path twice"})
		default:
			drafts[d.Path] = []byte(d.Yaml)
		}
	}
	// A file can't be a directory too: the overlay would hold a draft under a file (or under
	// another draft) that the loader never reads.
	for i, d := range docs {
		if _, ok := drafts[d.Path]; !ok {
			continue
		}
		for dir := path.Dir(d.Path); dir != "."; dir = path.Dir(dir) {
			_, isFile := cat.Files[dir]
			_, isDraft := drafts[dir]
			if isFile || isDraft {
				fields = append(fields, gen.FieldError{Field: fmt.Sprintf("%s[%d].path", field, i), Message: fmt.Sprintf("under %s, which is a file", dir)})
				break
			}
		}
	}
	if len(fields) > 0 {
		return nil, &apiError{status: http.StatusBadRequest, code: CodeInvalid, detail: "invalid drafts", fields: fields}
	}
	return drafts, nil
}

// maxDraftErrors bounds the errors a dry run with failing drafts names.
const maxDraftErrors = 20

// draftCatalog loads the catalog with drafts overlaid, as validateCatalog does; drafts that
// leave it with errors are a 400 naming them (at most maxDraftErrors).
func draftCatalog(cat *catalog.Catalog, drafts map[string][]byte) (*catalog.Catalog, error) {
	next, errs := catalog.LoadDir(catalog.Overlay(cat.Files, drafts), catalog.Options{})
	if next != nil {
		return next, nil
	}
	var fields []gen.FieldError
	for _, e := range errs {
		if e.Severity != catalog.SeverityError {
			continue
		}
		if len(fields) == maxDraftErrors {
			fields = append(fields, gen.FieldError{Field: "drafts", Message: "more errors: validate the drafts to see them all"})
			break
		}
		fields = append(fields, gen.FieldError{Field: "drafts", Message: e.Error()})
	}
	return nil, &apiError{status: http.StatusBadRequest, code: CodeInvalid, detail: "the drafts leave the catalog with errors", fields: fields}
}

// pipelines maps catalog.Pipelines to the API's: the catalog types carry the API's JSON shape,
// so they go through JSON.
func pipelines(c *catalog.Catalog) ([]gen.CatalogPipeline, error) {
	b, err := json.Marshal(catalog.Pipelines(c))
	if err != nil {
		return nil, fmt.Errorf("encode pipelines: %w", err)
	}
	out := []gen.CatalogPipeline{}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("encode pipelines: %w", err)
	}
	return out, nil
}

// catalogDiagnostic is a validation diagnostic as the API shows it.
func catalogDiagnostic(e catalog.Error) gen.CatalogDiagnostic {
	d := gen.CatalogDiagnostic{Code: e.Code, Message: e.Message, Severity: gen.CatalogDiagnosticSeverity(e.Severity)}
	if e.File != "" {
		f := e.File
		d.File = &f
	}
	if e.Line > 0 {
		l := e.Line
		d.Line = &l
	}
	if e.Field != "" {
		f := e.Field
		d.Field = &f
	}
	if e.Object.Kind != "" {
		d.Object = &gen.CatalogDiagnosticObject{Kind: e.Object.Kind, Name: e.Object.Name}
	}
	return d
}
