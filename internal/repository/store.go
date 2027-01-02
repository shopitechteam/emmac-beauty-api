package repository

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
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
	if err := store.requireTransactions(ctx); err != nil {
		_ = client.Disconnect(ctx)
		return nil, err
	}
	if err := store.EnsureIndexes(ctx); err != nil {
		_ = client.Disconnect(ctx)
		return nil, err
	}
	return store, nil
}

// Stock changes and their ledger entries are written in one transaction,
// which MongoDB only offers on a replica set or sharded cluster. Atlas is
// always one; a standalone server would fail every checkout, so refuse it.
func (s *Store) requireTransactions(ctx context.Context) error {
	var hello struct {
		SetName string `bson:"setName"`
		Msg     string `bson:"msg"`
	}
	if err := s.client.Database("admin").RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello); err != nil {
		return err
	}
	if hello.SetName == "" && hello.Msg != "isdbgrid" {
		return errors.New("MongoDB must be a replica set or sharded cluster: stock changes need transactions (start a local server with --replSet, or use Atlas)")
	}
	return nil
}

// WithTransaction runs fn in a transaction, retrying it when MongoDB reports
// a transient error such as a write conflict. fn may therefore run more than
// once and must not keep state between runs.
func (s *Store) WithTransaction(ctx context.Context, fn func(ctx context.Context) error) error {
	session, err := s.client.StartSession()
	if err != nil {
		return err
	}
	defer session.EndSession(ctx)
	_, err = session.WithTransaction(ctx, func(ctx context.Context) (any, error) { return nil, fn(ctx) })
	return err
}

// Watch follows changes to every collection of the database.
func (s *Store) Watch(ctx context.Context, pipeline mongo.Pipeline) (*mongo.ChangeStream, error) {
	return s.db.Watch(ctx, pipeline)
}

func (s *Store) Collection(name string) *mongo.Collection { return s.db.Collection(name) }
func (s *Store) Ping(ctx context.Context) error           { return s.client.Ping(ctx, nil) }
func (s *Store) Close(ctx context.Context) error          { return s.client.Disconnect(ctx) }
func (s *Store) Drop(ctx context.Context) error           { return s.db.Drop(ctx) }
