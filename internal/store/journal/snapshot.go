package journal

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/ContainerSolutions/factory/internal/store"
	"github.com/ContainerSolutions/factory/internal/store/memory"
)

// Format is the snapshot format this package reads and writes.
const Format = 1

// SnapshotObject is one object in a snapshot. created, at and v are kept beside obj because
// kinds without metadata (Event) don't carry them.
type SnapshotObject struct {
	Kind    string          `json:"kind"`
	Name    string          `json:"name"`
	V       string          `json:"v"`
	Created time.Time       `json:"created"`
	At      time.Time       `json:"at"`
	Obj     json.RawMessage `json:"obj"`
}

// FormatError is a snapshot whose format this package doesn't read.
type FormatError struct{ Got int }

func (e *FormatError) Error() string {
	return fmt.Sprintf("format %d, and this dispatcher reads format %d", e.Got, Format)
}

// WriteSnapshot writes the snapshot of recs at version v to w, one object per line (so it
// greps), in kind and name order. schema is the writer's schema version; 0 leaves it out (the
// file store's snapshots have none).
//
// It streams: each object's JSON goes to w as it is, never copied, so writing a snapshot
// allocates a little per object (its kind, name and times) and the buffer, not the store's
// size. A regression to encoding the whole snapshot in memory is what OOM-killed the AWS
// kit's dispatcher (objectstore's TestCompactionMemory guards it).
func WriteSnapshot(w io.Writer, recs []memory.Record, v uint64, schema int) error {
	if !slices.IsSortedFunc(recs, CompareRecords) {
		recs = slices.Clone(recs)
		slices.SortFunc(recs, CompareRecords)
	}
	bw := bufio.NewWriterSize(w, 256<<10)
	if schema > 0 {
		fmt.Fprintf(bw, `{"format":%d,"storeVersion":"%d","schema":%d,"objects":[`, Format, v, schema)
	} else {
		fmt.Fprintf(bw, `{"format":%d,"storeVersion":"%d","objects":[`, Format, v)
	}
	var head, compact []byte
	for i, r := range recs {
		var err error
		head, err = appendObjectHead(head[:0], r)
		if err != nil {
			return fmt.Errorf("encode %s: %w", r.Key, err)
		}
		obj := r.Data
		if !json.Valid(obj) {
			return fmt.Errorf("encode %s: its JSON is invalid", r.Key)
		}
		if bytes.ContainsAny(obj, "\n\r") { // keep one object per line
			buf := bytes.NewBuffer(compact[:0])
			if err := json.Compact(buf, obj); err != nil {
				return fmt.Errorf("encode %s: %w", r.Key, err)
			}
			compact = buf.Bytes()
			obj = compact
		}
		if i > 0 {
			_ = bw.WriteByte(',')
		}
		_ = bw.WriteByte('\n')
		_, _ = bw.Write(head)
		_, _ = bw.Write(obj)
		_ = bw.WriteByte('}')
	}
	_, _ = bw.WriteString("\n]}\n")
	if err := bw.Flush(); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}
	return nil
}

// CompareRecords orders records as a snapshot holds them: by kind, then name. A caller that
// sorts its records first (slices.SortFunc) saves WriteSnapshot a copy.
func CompareRecords(a, b memory.Record) int {
	return cmp.Or(cmp.Compare(a.Key.Kind, b.Key.Kind), cmp.Compare(a.Key.Name, b.Key.Name))
}

// appendObjectHead appends r's SnapshotObject up to its obj's value: {"kind":…,"obj":
func appendObjectHead(b []byte, r memory.Record) ([]byte, error) {
	b = append(b, `{"kind":`...)
	b = appendJSONString(b, r.Key.Kind)
	b = append(b, `,"name":`...)
	b = appendJSONString(b, r.Key.Name)
	b = append(b, `,"v":"`...)
	b = strconv.AppendUint(b, r.Version, 10)
	b = append(b, `","created":`...)
	var err error
	if b, err = appendJSONTime(b, r.Created); err != nil {
		return nil, err
	}
	b = append(b, `,"at":`...)
	if b, err = appendJSONTime(b, r.Updated); err != nil {
		return nil, err
	}
	return append(b, `,"obj":`...), nil
}

// appendJSONString appends s as a JSON string, as json.Marshal writes it.
func appendJSONString(b []byte, s string) []byte {
	for i := range len(s) {
		if c := s[i]; c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			q, _ := json.Marshal(s) // a string always encodes
			return append(b, q...)
		}
	}
	b = append(b, '"')
	b = append(b, s...)
	return append(b, '"')
}

// appendJSONTime appends t as json.Marshal writes it.
func appendJSONTime(b []byte, t time.Time) ([]byte, error) {
	if y := t.Year(); y < 0 || y >= 10000 {
		return nil, fmt.Errorf("time %s is outside the years JSON holds", t)
	}
	b = append(b, '"')
	b = t.AppendFormat(b, time.RFC3339Nano)
	return append(b, '"'), nil
}

// Header is a snapshot's header.
type Header struct {
	Format       int    `json:"format"`
	StoreVersion string `json:"storeVersion"`
	Schema       int    `json:"schema,omitzero"`
}

// ReadHeader parses a snapshot's header: a *FormatError for a format this package doesn't
// read. The format is decoded alone first, so another format's header fields can't fail it.
func ReadHeader(data []byte) (Header, error) {
	var f struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return Header{}, err
	}
	if f.Format != Format {
		return Header{Format: f.Format}, &FormatError{Got: f.Format}
	}
	var hdr Header
	if err := json.Unmarshal(data, &hdr); err != nil {
		return hdr, err
	}
	return hdr, nil
}

// ParseSnapshot loads a snapshot's objects into state, which must be empty, and returns its
// version and schema. A *FormatError is a format this package doesn't read; any other error
// is a corrupt snapshot, saying where.
func ParseSnapshot(data []byte, types map[string]reflect.Type, state State) (version uint64, schema int, err error) {
	hdr, version, err := ReadSnapshot(bytes.NewReader(data), types, state, nil)
	return version, hdr.Schema, err
}

// ReadSnapshot reads a snapshot from r into state, which must be empty, one object at a time:
// it never holds the snapshot's text, only the objects it keeps, and those without an Event's
// payload (store/payload.go). check, when not nil, is called with the header before any object
// is read, and its error is returned as it is (a newer schema refuses the load before any
// work). It returns the header and the version. A *FormatError is a format this package
// doesn't read; any other error is a corrupt snapshot, saying where. The header's fields come
// before "objects", as WriteSnapshot writes them.
func ReadSnapshot(r io.Reader, types map[string]reflect.Type, state State, check func(Header) error) (Header, uint64, error) {
	dec := json.NewDecoder(r)
	if err := expectDelim(dec, '{'); err != nil {
		return Header{}, 0, err
	}
	fields := map[string]json.RawMessage{}
	var hdr Header
	var version uint64
	headerDone := false
	finishHeader := func() error {
		if headerDone {
			return nil
		}
		headerDone = true
		var err error
		if hdr, version, err = headerOf(fields); err != nil {
			return err
		}
		if check != nil {
			return check(hdr)
		}
		return nil
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return hdr, 0, err
		}
		key, _ := tok.(string)
		if key != "objects" || headerDone {
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return hdr, 0, err
			}
			if !headerDone {
				fields[key] = raw
			}
			continue
		}
		if err := finishHeader(); err != nil {
			return hdr, 0, err
		}
		if err := readObjects(dec, types, state, version); err != nil {
			return hdr, 0, err
		}
	}
	if err := finishHeader(); err != nil { // a snapshot without "objects"
		return hdr, 0, err
	}
	if err := expectDelim(dec, '}'); err != nil {
		return hdr, 0, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return hdr, 0, errors.New("data after the snapshot")
	}
	return hdr, version, nil
}

// headerOf reads the header fields: the format first, so another format's fields can't fail it.
func headerOf(fields map[string]json.RawMessage) (Header, uint64, error) {
	var hdr Header
	if f, ok := fields["format"]; ok {
		if err := json.Unmarshal(f, &hdr.Format); err != nil {
			return hdr, 0, fmt.Errorf("format: %w", err)
		}
	}
	if hdr.Format != Format {
		return hdr, 0, &FormatError{Got: hdr.Format}
	}
	if f, ok := fields["storeVersion"]; ok {
		if err := json.Unmarshal(f, &hdr.StoreVersion); err != nil {
			return hdr, 0, fmt.Errorf("storeVersion: %w", err)
		}
	}
	if f, ok := fields["schema"]; ok {
		if err := json.Unmarshal(f, &hdr.Schema); err != nil {
			return hdr, 0, fmt.Errorf("schema: %w", err)
		}
	}
	version, err := store.ParseVersion("load", store.Key{}, hdr.StoreVersion)
	if err != nil {
		return hdr, 0, fmt.Errorf("storeVersion %q", hdr.StoreVersion)
	}
	if hdr.Schema < 0 {
		return hdr, 0, fmt.Errorf("schema %d", hdr.Schema)
	}
	return hdr, version, nil
}

// readObjects reads the objects array into state, one object at a time.
func readObjects(dec *json.Decoder, types map[string]reflect.Type, state State, version uint64) error {
	if err := expectDelim(dec, '['); err != nil {
		return fmt.Errorf("objects: %w", err)
	}
	for i := 0; dec.More(); i++ {
		var o SnapshotObject
		if err := dec.Decode(&o); err != nil {
			return fmt.Errorf("object %d: %w", i, err)
		}
		k := store.Key{Kind: o.Kind, Name: o.Name}
		bad := func(format string, args ...any) error {
			return fmt.Errorf("object %d (%s): %s", i, k, fmt.Sprintf(format, args...))
		}
		if k.Kind == "" || k.Name == "" {
			return bad("missing kind or name")
		}
		if types[k.Kind] == nil {
			return bad("%v", UnknownKind(k.Kind))
		}
		v, err := store.ParseVersion("load", k, o.V)
		if err != nil || v == 0 || v > version {
			return bad("version %q outside 1..%d", o.V, version)
		}
		if len(o.Obj) == 0 {
			return bad("missing obj")
		}
		if state[k] != nil {
			return bad("duplicate")
		}
		data, err := store.StripEventPayload(k.Kind, o.Obj)
		if err != nil {
			return bad("%v", err)
		}
		state[k] = &Entry{V: v, Created: o.Created, Updated: o.At, Data: data}
	}
	return expectDelim(dec, ']')
}

// expectDelim reads the next token, which must be d.
func expectDelim(dec *json.Decoder, d json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if got, ok := tok.(json.Delim); !ok || got != d {
		return fmt.Errorf("want %q, got %v", d, tok)
	}
	return nil
}
