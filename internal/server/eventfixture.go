package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/apiserver/gen"
	"github.com/ContainerSolutions/factory/internal/controllers"
	"github.com/ContainerSolutions/factory/internal/store"
)

// CodeFixtureNotRecorded is getEventFixture's 409 for an event whose mark holds no work item
// view: not processed yet, processed before marks kept one, or for no work item.
const CodeFixtureNotRecorded = "fixture-not-recorded"

// GetEventFixture implements gen.StrictServerInterface: the stored event and the work item view
// the rule controller evaluated it against (EventStatus.View), a rule fixture's event.json and
// workitem.json (factory rules fixture).
func (s *Server) GetEventFixture(ctx context.Context, req gen.GetEventFixtureRequestObject) (gen.GetEventFixtureResponseObject, error) {
	var ev v1alpha1.Event
	if err := s.d.Store.Get(ctx, store.Key{Kind: v1alpha1.KindEvent, Name: req.Id}, &ev); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, problemf(http.StatusNotFound, CodeNotFound, "no event %q", req.Id)
		}
		return nil, err
	}
	var st controllers.EventStatus
	if err := s.d.Store.Get(ctx, store.Key{Kind: controllers.KindEventStatus, Name: req.Id}, &st); err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if st.View == nil {
		return nil, problemf(http.StatusConflict, CodeFixtureNotRecorded, "event %q has no recorded work item view: not processed yet, processed by an older dispatcher, or no rule fires for it", req.Id)
	}
	b, err := json.Marshal(st.View)
	if err != nil {
		return nil, fmt.Errorf("encode the view of event %s: %w", req.Id, err)
	}
	var view map[string]any
	if err := json.Unmarshal(b, &view); err != nil {
		return nil, fmt.Errorf("encode the view of event %s: %w", req.Id, err)
	}
	return gen.GetEventFixture200JSONResponse{Event: ev, WorkItem: view}, nil
}
