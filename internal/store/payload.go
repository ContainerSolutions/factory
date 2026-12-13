package store

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

// An Event's data.raw, the provider payload (a GitHub webhook body, ~16 KB), is never stored:
// no store keeps it in memory, in a snapshot or in a log, and nothing reads it back (rules never
// see it, and the API, the UI and the CLI never show it). On the AWS kit it was 88% of the
// state. Writes drop it (WithoutEventPayload) and loads drop it from state written before
// (StripEventPayload), so the first start after an upgrade already holds Events without it and
// the next snapshot is written without it. Design: store.md §Event payloads.

// WithoutEventPayload returns obj without an Event's data.raw: a shallow copy of an Event that
// has one, obj itself otherwise. obj is never changed.
func WithoutEventPayload(obj Object) Object {
	ev, ok := obj.(*v1alpha1.Event)
	if !ok || ev.Data.Raw == nil {
		return obj
	}
	cp := *ev
	cp.Data.Raw = nil
	return &cp
}

// rawKey is how an encoded Event's payload starts; data without it has none (json.Marshal and
// the stores never add spaces, and an escaped key would still decode as "raw", so the check
// below decodes whenever the key may be there).
var rawKey = []byte(`"raw"`)

// StripEventPayload returns data, an encoded object of kind, without an Event's data.raw: data
// itself when it has none (or isn't an Event), else the Event encoded again without it.
func StripEventPayload(kind string, data []byte) ([]byte, error) {
	if kind != v1alpha1.KindEvent || !bytes.Contains(data, rawKey) {
		return data, nil
	}
	var ev v1alpha1.Event
	if err := json.Unmarshal(data, &ev); err != nil {
		return nil, fmt.Errorf("decode the event to drop its payload: %w", err)
	}
	if ev.Data.Raw == nil {
		return data, nil
	}
	ev.Data.Raw = nil
	out, err := json.Marshal(&ev)
	if err != nil {
		return nil, fmt.Errorf("encode the event without its payload: %w", err)
	}
	return out, nil
}
