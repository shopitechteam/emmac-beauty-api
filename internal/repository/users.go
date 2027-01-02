package repository

import (
	"context"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/domain"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type Users struct{ store *Store }

func (s *Store) Users() Users { return Users{store: s} }

func (r Users) ByEmail(ctx context.Context, email string) (domain.User, error) {
	var user domain.User
	err := r.store.Collection("users").FindOne(ctx, bson.M{"email": email}).Decode(&user)
	return user, err
}

func (r Users) ActiveByID(ctx context.Context, id bson.ObjectID) (domain.User, error) {
	var user domain.User
	err := r.store.Collection("users").FindOne(ctx, bson.M{"_id": id, "status": "active"}).Decode(&user)
	return user, err
}

func (r Users) ByRefreshHash(ctx context.Context, hash string) (domain.User, error) {
	var user domain.User
	err := r.store.Collection("users").FindOne(ctx, bson.M{"refreshTokens.tokenHash": hash}).Decode(&user)
	return user, err
}

func (r Users) CreateLocal(ctx context.Context, user domain.User) error {
	_, err := r.store.Collection("users").InsertOne(ctx, bson.M{"_id": user.ID, "email": user.Email, "passwordHash": user.PasswordHash, "firstName": user.FirstName, "lastName": user.LastName, "phone": user.Phone, "roles": user.Roles, "status": user.Status, "emailVerified": false, "refreshTokens": bson.A{}, "sessionVersion": 0, "createdAt": user.CreatedAt, "updatedAt": user.UpdatedAt})
	return err
}

func (r Users) AddRefresh(ctx context.Context, user domain.User, record domain.RefreshRecord) (bool, error) {
	filter := bson.M{"_id": user.ID, "status": "active", "sessionVersion": user.SessionVersion}
	if user.SessionVersion == 0 {
		delete(filter, "sessionVersion")
		filter["$or"] = bson.A{bson.M{"sessionVersion": 0}, bson.M{"sessionVersion": bson.M{"$exists": false}}}
	}
	update := bson.M{"$push": bson.M{"refreshTokens": bson.M{"$each": bson.A{record}, "$slice": -32}}}
	result, err := r.store.Collection("users").UpdateOne(ctx, filter, update)
	return err == nil && result.MatchedCount == 1, err
}

func (r Users) RemoveRefresh(ctx context.Context, id bson.ObjectID, hash string) (bool, error) {
	res, err := r.store.Collection("users").UpdateOne(ctx, bson.M{"_id": id, "refreshTokens.tokenHash": hash}, bson.M{"$pull": bson.M{"refreshTokens": bson.M{"tokenHash": hash}}})
	return err == nil && res.MatchedCount > 0, err
}

func (r Users) RemoveRefreshByHash(ctx context.Context, hash string) error {
	_, err := r.store.Collection("users").UpdateOne(ctx, bson.M{"refreshTokens.tokenHash": hash}, bson.M{"$pull": bson.M{"refreshTokens": bson.M{"tokenHash": hash}}})
	return err
}

func (r Users) RecordLogin(ctx context.Context, id bson.ObjectID) error {
	_, err := r.store.Collection("users").UpdateByID(ctx, id, bson.M{"$set": bson.M{"lastLoginAt": time.Now().UTC()}})
	return err
}

func (r Users) CountByEmail(ctx context.Context, email string) (int64, error) {
	return r.store.Collection("users").CountDocuments(ctx, bson.M{"email": email}, options.Count().SetLimit(1))
}

func (r Users) UpdateProfile(ctx context.Context, id bson.ObjectID, firstName, lastName, phone string) error {
	_, err := r.store.Collection("users").UpdateOne(ctx, bson.M{"_id": id, "status": "active"}, bson.M{"$set": bson.M{"firstName": firstName, "lastName": lastName, "phone": phone, "updatedAt": time.Now().UTC()}})
	return err
}

func (r Users) ReplaceAddresses(ctx context.Context, id bson.ObjectID, updatedAt time.Time, addresses []domain.SavedAddress) (bool, error) {
	next := time.Now().UTC()
	if next.Before(updatedAt.Add(time.Millisecond)) {
		next = updatedAt.Add(time.Millisecond)
	}
	result, err := r.store.Collection("users").UpdateOne(ctx, bson.M{"_id": id, "status": "active", "updatedAt": updatedAt}, bson.M{"$set": bson.M{"addresses": addresses, "updatedAt": next}})
	return err == nil && result.MatchedCount > 0, err
}

func (r Users) ChangePassword(ctx context.Context, id bson.ObjectID, hash string) error {
	_, err := r.store.Collection("users").UpdateOne(ctx, bson.M{"_id": id, "status": "active"}, bson.M{"$set": bson.M{"passwordHash": hash, "refreshTokens": bson.A{}, "updatedAt": time.Now().UTC()}, "$inc": bson.M{"sessionVersion": 1}})
	return err
}

func (r Users) CountOpenOrders(ctx context.Context, id bson.ObjectID) (int64, error) {
	return r.store.Collection("orders").CountDocuments(ctx, bson.M{"user": id, "status": bson.M{"$nin": bson.A{"delivered", "cancelled"}}}, options.Count().SetLimit(1))
}

func (r Users) CloseAccount(ctx context.Context, id bson.ObjectID) error {
	_, err := r.store.Collection("users").UpdateOne(ctx, bson.M{"_id": id, "status": "active"}, bson.M{"$set": bson.M{
		"status": "closed", "email": "closed-" + id.Hex() + "@accounts.invalid", "passwordHash": "", "firstName": "", "lastName": "", "phone": "", "addresses": bson.A{}, "refreshTokens": bson.A{}, "updatedAt": time.Now().UTC(),
	}})
	if err != nil {
		return err
	}
	// Messages hold the person's email and phone, so they go too.
	for _, name := range []string{"stock_alerts", "notification_deliveries", "notifications"} {
		if _, err := r.store.Collection(name).DeleteMany(ctx, bson.M{"user": id}); err != nil {
			return err
		}
	}
	return nil
}

// AdvisorPhotos lists the stored photos in a person's Beauty Advisor chats.
func (r Users) AdvisorPhotos(ctx context.Context, id bson.ObjectID) ([]string, error) {
	var keys []string
	err := r.store.Collection("routine_chats").Distinct(ctx, "turns.photoKey", bson.M{"owner": "user:" + id.Hex()}).Decode(&keys)
	return keys, err
}

func (r Users) DeleteAdvisorChats(ctx context.Context, id bson.ObjectID) error {
	_, err := r.store.Collection("routine_chats").DeleteMany(ctx, bson.M{"owner": "user:" + id.Hex()})
	return err
}

func (r Users) ByGoogleSubject(ctx context.Context, subject string) (domain.User, error) {
	var user domain.User
	err := r.store.Collection("users").FindOne(ctx, bson.M{"googleSubject": subject}).Decode(&user)
	return user, err
}

func (r Users) CreateGoogle(ctx context.Context, user domain.User) error {
	_, err := r.store.Collection("users").InsertOne(ctx, user)
	return err
}

func (r Users) LinkGoogle(ctx context.Context, user domain.User, subject string) (bool, error) {
	filter := bson.M{"_id": user.ID, "email": user.Email, "status": "active", "passwordHash": user.PasswordHash,
		"roles": bson.M{"$nin": bson.A{"admin", "attendant"}}, "googleSubject": bson.M{"$exists": false}}
	update := bson.M{"$set": bson.M{"googleSubject": subject, "emailVerified": true, "updatedAt": time.Now().UTC()}}
	result, err := r.store.Collection("users").UpdateOne(ctx, filter, update)
	return err == nil && result.MatchedCount == 1, err
}

func (r Users) SetGooglePassword(ctx context.Context, user domain.User, hash string) (bool, error) {
	filter := bson.M{"_id": user.ID, "status": "active", "googleSubject": user.GoogleSubject, "passwordHash": "",
		"roles": bson.M{"$nin": bson.A{"admin", "attendant"}}}
	update := bson.M{"$set": bson.M{"passwordHash": hash, "refreshTokens": bson.A{}, "updatedAt": time.Now().UTC()},
		"$inc": bson.M{"sessionVersion": 1}}
	result, err := r.store.Collection("users").UpdateOne(ctx, filter, update)
	return err == nil && result.MatchedCount == 1, err
}
