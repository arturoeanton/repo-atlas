package events

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

type Event struct {
	ID        primitive.ObjectID `bson:"_id,omitempty"`
	Kind      string             `bson:"kind"`
	UserEmail string             `bson:"user_email"`
	At        time.Time          `bson:"at"`
}

type Store struct {
	events *mongo.Collection
}

func NewStore(db *mongo.Database) *Store {
	return &Store{events: db.Collection("events")}
}

func (s *Store) Add(ctx context.Context, e Event) error {
	_, err := s.events.InsertOne(ctx, &e)
	return err
}

func (s *Store) Recent(ctx context.Context) (*mongo.Cursor, error) {
	return s.events.Find(ctx, bson.M{"kind": "login"})
}

func (s *Store) Reset(ctx context.Context) error {
	_, err := s.events.DeleteMany(ctx, bson.M{})
	return err
}
