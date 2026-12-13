package objectstore

import (
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/store"
)

// The object store's own internal kinds. Neither holds a secret.
const (
	// KindStoreLock is a lock record older releases wrote through the log. Locks live outside
	// the log now (lock.go): a load and a sync skip these records and entries, so an old log
	// loads as it is, and nothing writes them. The kind stays registered (and in the schema
	// golden) for the logs that still hold them.
	KindStoreLock = "StoreLock"
	// KindTranscriptBlob indexes one transcript blob (or environment log), named after it.
	KindTranscriptBlob = "TranscriptBlob"
)

// StoreLock is an older release's lock record: who held it until when, on the holder's store
// clock. Nothing writes it any more (KindStoreLock).
type StoreLock struct {
	v1alpha1.TypeMeta
	Metadata v1alpha1.ObjectMeta `json:"metadata"`
	// Holder is the holding store's instance id.
	Holder string `json:"holder"`
	// Token is random per Lock: it tells two holds by one instance apart in the log.
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

var _ store.MetaObject = (*StoreLock)(nil)

// GetName returns metadata.name: the lock's name.
func (l *StoreLock) GetName() string { return l.Metadata.Name }

// GetObjectMeta implements store.MetaObject.
func (l *StoreLock) GetObjectMeta() *v1alpha1.ObjectMeta { return &l.Metadata }

// TranscriptBlob indexes a transcript's current blob: its id (each put writes a new blob,
// transcripts/<run>.<id>.jsonl.gz), its size and when it was put, on the store's clock. Reads
// follow the id; the caps, eviction (oldest PutAt first) and retention read the records from
// memory, since a bucket listing can't give them on every backend. createdAt can't serve,
// because an update keeps it and a replaced blob counts as new.
type TranscriptBlob struct {
	v1alpha1.TypeMeta
	Metadata v1alpha1.ObjectMeta `json:"metadata"`
	ID       string              `json:"id"`
	Size     int64               `json:"size"`
	PutAt    time.Time           `json:"putAt"`
}

var _ store.MetaObject = (*TranscriptBlob)(nil)

// GetName returns metadata.name: the blob's run name (store.TranscriptStore's).
func (b *TranscriptBlob) GetName() string { return b.Metadata.Name }

// GetObjectMeta implements store.MetaObject.
func (b *TranscriptBlob) GetObjectMeta() *v1alpha1.ObjectMeta { return &b.Metadata }

// ownKinds are registered with every object store.
func ownKinds() map[string]store.Object {
	return map[string]store.Object{
		KindStoreLock:      &StoreLock{},
		KindTranscriptBlob: &TranscriptBlob{},
	}
}
