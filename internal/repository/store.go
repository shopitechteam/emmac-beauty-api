package repository

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Store owns the MongoDB connection and the collections used by repositories.
type Store struct {
	client *mongo.Client
	db     *mongo.Database
}

func Open(ctx context.Context, uri, database string) (*Store, error) {
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(ctx)
		return nil, err
	}
	store := &Store{client: client, db: client.Database(database)}
	if err := store.EnsureIndexes(ctx); err != nil {
		_ = client.Disconnect(ctx)
		return nil, err
	}
	return store, nil
}

func (s *Store) Collection(name string) *mongo.Collection { return s.db.Collection(name) }
func (s *Store) Ping(ctx context.Context) error           { return s.client.Ping(ctx, nil) }
func (s *Store) Close(ctx context.Context) error          { return s.client.Disconnect(ctx) }
func (s *Store) Drop(ctx context.Context) error           { return s.db.Drop(ctx) }
