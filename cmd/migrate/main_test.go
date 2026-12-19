package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/repository"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMigrateMedia(t *testing.T) {
	uri := os.Getenv("INTEGRATION_MONGO_URI")
	if uri == "" {
		t.Skip("set INTEGRATION_MONGO_URI to run MongoDB integration test")
	}
	ctx := context.Background()
	store, err := repository.Open(ctx, uri, "emmac_media_test_"+time.Now().Format("150405000000"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close(ctx)
	defer store.Drop(ctx)
	id := bson.NewObjectID()
	_, err = store.Collection("products").InsertOne(ctx, bson.M{"_id": id, "slug": "legacy-media", "images": bson.A{bson.M{"key": "second.jpg", "position": 2}, bson.M{"key": "first.jpg", "position": 1}}, "video": bson.M{"key": "clip.mp4"}, "variants": bson.A{bson.M{"_id": bson.NewObjectID(), "imageKeys": bson.A{}}}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := migrateMedia(ctx, store); err != nil {
			t.Fatal(err)
		}
	}
	var row bson.M
	if err := store.Collection("products").FindOne(ctx, bson.M{"_id": id}).Decode(&row); err != nil {
		t.Fatal(err)
	}
	if _, exists := row["images"]; exists {
		t.Fatal("legacy images remain")
	}
	if _, exists := row["video"]; exists {
		t.Fatal("legacy video remains")
	}
	var updated struct {
		Variants []struct {
			ImageKeys []string `bson:"imageKeys"`
			VideoKey  string   `bson:"videoKey"`
		} `bson:"variants"`
	}
	if err := store.Collection("products").FindOne(ctx, bson.M{"_id": id}).Decode(&updated); err != nil {
		t.Fatal(err)
	}
	variant := updated.Variants[0]
	if len(variant.ImageKeys) != 2 || variant.ImageKeys[0] != "first.jpg" || variant.ImageKeys[1] != "second.jpg" || variant.VideoKey != "clip.mp4" {
		t.Fatalf("variant media: %v", variant)
	}
}
