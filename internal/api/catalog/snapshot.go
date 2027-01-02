package catalog

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// snapshot keeps a small collection in memory for screens that need all of it,
// such as stock totals. It is never stale: each read first asks the database
// for a checksum of the documents (one short trip) and downloads only those
// that changed, whoever changed them. Downloading everything each time took
// seconds.
//
// The documents are shared between requests, so callers must not modify them.
type snapshot[T any] struct {
	match  bson.M
	fields bson.M

	mu   sync.RWMutex
	sum  checksum
	docs map[bson.ObjectID]hashed[T]
	rows []T

	// refreshing lets one request download while the others wait for it.
	refreshing sync.Mutex
}

type hashed[T any] struct {
	ID   bson.ObjectID `bson:"_id"`
	Hash int64         `bson:"hash"`
	Doc  T             `bson:"doc"`
}

// checksum adds up the hash of every document. Hashes are cut to 40 bits so
// the sum stays an exact whole number.
type checksum struct {
	Count int   `bson:"count"`
	Sum   int64 `bson:"sum"`
}

const hashRange = int64(1) << 40

func (s *snapshot[T]) pipeline(match bson.M, rest ...bson.D) mongo.Pipeline {
	return append(mongo.Pipeline{
		{{Key: "$match", Value: match}},
		{{Key: "$project", Value: s.fields}},
		{{Key: "$project", Value: bson.M{"doc": "$$ROOT", "hash": bson.M{"$mod": bson.A{bson.M{"$toHashedIndexKey": "$$ROOT"}, hashRange}}}}},
	}, rest...)
}

// all returns every document as the database has it now.
func (s *snapshot[T]) all(ctx context.Context, from *mongo.Collection) ([]T, error) {
	// A cold cache needs the whole projection. Skip the checksum round trip.
	if s.cold() {
		s.refreshing.Lock()
		if s.cold() {
			defer s.refreshing.Unlock()
			return s.refreshBounded(ctx, from)
		}
		s.refreshing.Unlock()
	}
	want, err := s.current(ctx, from)
	if err != nil {
		return nil, err
	}
	if docs, ok := s.held(want); ok {
		return docs, nil
	}
	s.refreshing.Lock()
	defer s.refreshing.Unlock()
	// Another request may have fetched the change while this one waited.
	if docs, ok := s.held(want); ok {
		return docs, nil
	}
	return s.refreshBounded(ctx, from)
}

func (s *snapshot[T]) cold() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.docs == nil
}

func (s *snapshot[T]) refreshBounded(ctx context.Context, from *mongo.Collection) ([]T, error) {
	// Finish a refresh that outlasts its caller so the next request can reuse it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	return s.refresh(ctx, from)
}

func (s *snapshot[T]) current(ctx context.Context, from *mongo.Collection) (checksum, error) {
	cur, err := from.Aggregate(ctx, s.pipeline(s.match, bson.D{{Key: "$group", Value: bson.M{"_id": nil, "count": bson.M{"$sum": 1}, "sum": bson.M{"$sum": "$hash"}}}}))
	if err != nil {
		return checksum{}, err
	}
	var rows []checksum
	if err := cur.All(ctx, &rows); err != nil || len(rows) == 0 {
		return checksum{}, err
	}
	return rows[0], nil
}

// held returns the documents in memory if they are the ones wanted.
func (s *snapshot[T]) held(want checksum) ([]T, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.docs == nil || s.sum != want {
		return nil, false
	}
	return s.rows, true
}

func (s *snapshot[T]) refresh(ctx context.Context, from *mongo.Collection) ([]T, error) {
	s.mu.RLock()
	old := s.docs
	s.mu.RUnlock()
	next := map[bson.ObjectID]hashed[T]{}
	match := s.match
	if old != nil {
		listed, err := s.fetch(ctx, from, s.match, bson.D{{Key: "$project", Value: bson.M{"hash": 1}}})
		if err != nil {
			return nil, err
		}
		changed := bson.A{}
		for _, row := range listed {
			if have, ok := old[row.ID]; ok && have.Hash == row.Hash {
				next[row.ID] = have
			} else {
				changed = append(changed, row.ID)
			}
		}
		match = bson.M{"$and": bson.A{s.match, bson.M{"_id": bson.M{"$in": changed}}}}
	}
	fetched, err := s.fetch(ctx, from, match)
	if err != nil {
		return nil, err
	}
	for _, row := range fetched {
		next[row.ID] = row
	}
	// Summed from what is held, not from what was asked for: a write during
	// the download then shows up as a difference on the next read.
	sum := checksum{Count: len(next)}
	for _, row := range next {
		sum.Sum += row.Hash
	}
	ordered := make([]hashed[T], 0, len(next))
	for _, row := range next {
		ordered = append(ordered, row)
	}
	slices.SortFunc(ordered, func(x, y hashed[T]) int { return bytes.Compare(x.ID[:], y.ID[:]) })
	rows := make([]T, len(ordered))
	for i := range ordered {
		rows[i] = ordered[i].Doc
	}
	s.mu.Lock()
	s.docs, s.sum, s.rows = next, sum, rows
	s.mu.Unlock()
	return rows, nil
}

func (s *snapshot[T]) fetch(ctx context.Context, from *mongo.Collection, match bson.M, rest ...bson.D) ([]hashed[T], error) {
	// One batch: the default of 101 documents would cost a second trip.
	cur, err := from.Aggregate(ctx, s.pipeline(match, rest...), options.Aggregate().SetBatchSize(5000))
	if err != nil {
		return nil, err
	}
	var rows []hashed[T]
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

type categoryNode struct {
	ID     bson.ObjectID  `bson:"_id"`
	Name   string         `bson:"name"`
	Parent *bson.ObjectID `bson:"parent"`
}

func stockSnapshot() *snapshot[Product] {
	return &snapshot[Product]{
		match: bson.M{"status": bson.M{"$ne": "archived"}},
		fields: bson.M{
			"name": 1, "slug": 1, "status": 1, "brand": 1, "category": 1, "stats.unitsSold": 1,
			"variants._id": 1, "variants.sku": 1, "variants.attributes.value": 1, "variants.attributes.unit": 1,
			"variants.price": 1, "variants.costPrice": 1, "variants.barcode": 1, "variants.nextExpiryDate": 1,
			"variants.stock": 1, "variants.reserved": 1, "variants.lowStockThreshold": 1,
			"variants.isOnRequest": 1, "variants.imageKeys": 1, "variants.isActive": 1,
		},
	}
}

func categorySnapshot() *snapshot[categoryNode] {
	return &snapshot[categoryNode]{match: bson.M{}, fields: bson.M{"name": 1, "parent": 1}}
}

// stockProducts is every draft and active product with the fields stock
// screens use, oldest first.
func (a *Handler) stockProducts(ctx context.Context) ([]Product, error) {
	return a.stock.all(ctx, a.collection("products"))
}

// Warm downloads the snapshots so the first person to open a stock screen
// after a restart does not wait for them.
func (a *Handler) Warm(ctx context.Context) error {
	if _, err := a.stockProducts(ctx); err != nil {
		return err
	}
	_, err := a.categories.all(ctx, a.collection("categories"))
	return err
}
