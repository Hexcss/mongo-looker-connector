package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
)

func TestBoundedReferenceReadUsesForeignEndpointAndLiteralDocuments(t *testing.T) {
	base, err := mongo.Connect(options.Client().SetHosts([]string{"localhost:1"}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { base.Disconnect(context.Background()) })
	for _, tc := range []struct {
		name     string
		docs     bson.A
		overflow bool
	}{
		{"empty", bson.A{}, false},
		{"literal", bson.A{bson.D{{Key: "_id", Value: "$sensitive"}, {Key: "value", Value: "$$NOW"}}}, false},
		{"rows", func() bson.A {
			a := bson.A{}
			for range maxReferenceRows + 1 {
				a = append(a, bson.D{{Key: "x", Value: 1}})
			}
			return a
		}(), true},
		{"bytes", bson.A{bson.D{{Key: "_id", Value: strings.Repeat("x", maxReferenceBytes)}}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "reference.regions", "firstBatch": tc.docs}}}
			opts := options.Client()
			opts.Deployment = drivertest.NewMockDeployment(reply)
			remote, err := mongo.Connect(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer remote.Disconnect(context.Background())
			ctx := WithReferenceDatabases(context.Background(), map[string]ReferenceDatabase{"reference": {Database: remote.Database("reference")}})
			stages, err := parsePipeline([]byte(`[{"$lookup":{"from":{"db":"reference","coll":"regions"},"localField":"region","foreignField":"_id","as":"geo"}}]`))
			if err != nil {
				t.Fatal(err)
			}
			reads, err := prepareReferences(ctx, base.Database("sales").Collection("orders"), stages)
			if tc.overflow {
				if !errors.Is(err, ErrLimit) {
					t.Fatal(err)
				}
				return
			}
			if err != nil || len(reads) != 1 || reads[0].collection.Database().Client() != remote {
				t.Fatal("reference endpoint", err)
			}
			data, err := bson.Marshal(stages[0])
			if err != nil {
				t.Fatal(err)
			}
			input := bson.Raw(data).Lookup("$addFields", "geo", "$filter", "input", "$literal")
			items, err := input.Array().Values()
			if err != nil || len(items) != len(tc.docs) {
				t.Fatal("literal data", err)
			}
			if tc.name == "literal" && items[0].Document().Lookup("value").StringValue() != "$$NOW" {
				t.Fatal("changed literal")
			}
		})
	}
}
