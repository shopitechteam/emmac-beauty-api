package main

import (
	"context"
	"log/slog"
	"os"
	"sort"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/config"
	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type legacyProduct struct {
	ID     bson.ObjectID `bson:"_id"`
	Images []struct {
		Key      string `bson:"key"`
		Position int    `bson:"position"`
	} `bson:"images"`
	Video struct {
		Key       string `bson:"key"`
		PosterKey string `bson:"posterKey"`
	} `bson:"video"`
	Variants []struct {
		ImageKeys []string `bson:"imageKeys"`
		VideoKey  string   `bson:"videoKey"`
	} `bson:"variants"`
}

var migrations = map[string]func(context.Context, *repository.Store) error{
	"variant-media": migrateMedia,
	"inventory-ledger": func(ctx context.Context, store *repository.Store) error {
		_, err := migrateInventory(ctx, store)
		return err
	},
}

func main() {
	if len(os.Args) != 2 || migrations[os.Args[1]] == nil {
		slog.Error("usage: go run ./cmd/migrate variant-media|inventory-ledger")
		os.Exit(2)
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		slog.Error("configuration", "error", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	store, err := repository.Open(ctx, cfg.MongoURI, cfg.Database)
	if err != nil {
		slog.Error("database", "error", err)
		os.Exit(1)
	}
	defer store.Close(context.Background())
	if err := migrations[os.Args[1]](ctx, store); err != nil {
		slog.Error("migration "+os.Args[1], "error", err)
		os.Exit(1)
	}
}

func migrateMedia(ctx context.Context, store *repository.Store) error {
	products := store.Collection("products")
	cur, err := products.Find(ctx, bson.M{"$or": bson.A{bson.M{"images": bson.M{"$exists": true}}, bson.M{"video": bson.M{"$exists": true}}}})
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	scanned, moved := 0, 0
	for cur.Next(ctx) {
		var product legacyProduct
		if err := cur.Decode(&product); err != nil {
			return err
		}
		scanned++
		update := bson.M{}
		if len(product.Variants) > 0 {
			sort.Slice(product.Images, func(i, j int) bool { return product.Images[i].Position < product.Images[j].Position })
			keys := []string{}
			for _, image := range product.Images {
				if image.Key != "" {
					keys = append(keys, image.Key)
				}
			}
			if len(keys) > 0 && len(product.Variants[0].ImageKeys) == 0 {
				update["variants.0.imageKeys"] = keys
			}
			if product.Video.Key != "" && product.Variants[0].VideoKey == "" {
				update["variants.0.videoKey"] = product.Video.Key
				if product.Video.PosterKey != "" {
					update["variants.0.videoPosterKey"] = product.Video.PosterKey
				}
			}
		}
		patch := bson.M{"$unset": bson.M{"images": "", "video": ""}}
		if len(update) > 0 {
			patch["$set"] = update
			moved++
		}
		if _, err := products.UpdateByID(ctx, product.ID, patch); err != nil {
			return err
		}
	}
	if err := cur.Err(); err != nil {
		return err
	}
	slog.Info("media migration complete", "scanned", scanned, "moved", moved, "skipped", scanned-moved)
	return nil
}
