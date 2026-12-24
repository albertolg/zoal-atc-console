package navdata

import "context"

// Store is where datasets live between the process that built one and the
// processes that read it.
//
// Everything on it is addressed by dataset ID except the active pointer, which
// is the single mutable fact in the whole design: building is additive, and
// only activation changes what a console will use.
type Store interface {
	// Lease claims the right to build one dataset. A second console surveying
	// the same installation finds the same dataset ID and must not parse it
	// again; it waits for the builder or reads what is already there.
	Lease(ctx context.Context, datasetID, owner string) (bool, error)
	// Release drops a lease, so a build that failed does not block the next
	// attempt until the lease expires.
	Release(ctx context.Context, datasetID, owner string) error

	PutChunk(ctx context.Context, datasetID string, ref ChunkRef, body []byte) error
	Chunk(ctx context.Context, datasetID string, ref ChunkRef) ([]byte, bool, error)

	// PutManifest stores a complete manifest. It does not activate it: a
	// dataset is only complete once every chunk it names is already stored.
	PutManifest(ctx context.Context, manifest Manifest) error
	Manifest(ctx context.Context, datasetID string) (Manifest, bool, error)

	// Activate switches the dataset consoles read, returning the one it
	// replaced so it can be kept for a rollback window.
	Activate(ctx context.Context, datasetID string) (string, error)
	// Active is the dataset a console should read now.
	Active(ctx context.Context) (string, bool, error)
}
