package engine

import (
	"context"
	"encoding/json"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestStableChartOrderPreservesRankAcrossBatches(t *testing.T) {
	for _, tc := range []struct {
		pipe  string
		sorts []bson.D
	}{
		{`[]`, []bson.D{{{Key: "_id", Value: 1}}}},
		{`[{"$sort":{"amount":-1}},{"$limit":3},{"$project":{"_id":0,"region":1,"amount":1}}]`, []bson.D{{{Key: "amount", Value: int64(-1)}, {Key: "_id", Value: 1}}}},
		{`[{"$group":{"_id":"$region","n":{"$sum":1}}},{"$project":{"_id":0,"region":"$_id","n":1}},{"$sort":{"n":-1}},{"$limit":5}]`, []bson.D{{{Key: "n", Value: int64(-1)}, {Key: "__mlcOrder", Value: 1}}}},
	} {
		stages, err := parsePipeline(json.RawMessage(tc.pipe))
		if err != nil {
			t.Fatal(err)
		}
		stages, err = stableChartOrder(stages, []Field{{"amount", "NUMBER"}}, "test")
		if err != nil {
			t.Fatal(err)
		}
		var sorts []bson.D
		for _, stage := range stages {
			if stage[0].Key == "$sort" {
				sorts = append(sorts, stage[0].Value.(bson.D))
			}
		}
		if !reflect.DeepEqual(sorts, tc.sorts) {
			t.Fatalf("%s: got sorts %v want %v", tc.pipe, sorts, tc.sorts)
		}
	}
}

// Exercise the same native database semantics that custom collations and sort/limit use in production.
func TestMongoChartBatchesAndExactFilters(t *testing.T) {
	uri := os.Getenv("MLC_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("set MLC_TEST_MONGO_URI to a disposable server")
	}
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	db := client.Database("mlc_chart_" + bson.NewObjectID().Hex())
	defer db.Drop(context.Background())
	if err := db.CreateCollection(t.Context(), "sales", options.CreateCollection().SetCollation(&options.Collation{Locale: "en", Strength: 1})); err != nil {
		t.Fatal(err)
	}
	coll := db.Collection("sales")
	docs := []any{bson.M{"_id": 1, "region": "Nórth", "amount": 7}, bson.M{"_id": 2, "region": "east", "amount": 8}, bson.M{"_id": 3, "region": "west", "amount": 8}}
	for i := 0; i <= maxRows; i++ {
		docs = append(docs, bson.M{"_id": i + 4, "region": "NORTH", "amount": 0})
	}
	if _, err := coll.InsertMany(t.Context(), docs); err != nil {
		t.Fatal(err)
	}
	schema := []Field{{"region", "TEXT"}, {"amount", "NUMBER"}}
	filtered, err := DatasetQuery(t.Context(), coll, json.RawMessage(`[{"$match":{"region":"north"}}]`), schema, []string{"amount"}, nil, map[string]json.RawMessage{"region": json.RawMessage(`"Nórth"`)}, ChartOrder, false)
	if err != nil || !reflect.DeepEqual(filtered.Rows, [][]any{{int64(7)}}) {
		t.Fatalf("collated pipeline and exact report filter: %v %v", filtered, err)
	}
	pipe := json.RawMessage(`[{"$group":{"_id":"$region","amount":{"$sum":"$amount"}}},{"$project":{"_id":0,"region":"$_id","amount":1}},{"$sort":{"amount":-1}},{"$limit":2}]`)
	for _, tc := range []struct {
		fields []string
		rows   [][]any
	}{
		{[]string{"region"}, [][]any{{"east"}, {"west"}}}, {[]string{"amount"}, [][]any{{int64(8)}, {int64(8)}}},
		{[]string{"amount", "region"}, [][]any{{int64(8), "east"}, {int64(8), "west"}}},
	} {
		got, err := DatasetQuery(t.Context(), coll, pipe, schema, tc.fields, nil, nil, ChartOrder, false)
		if err != nil || !reflect.DeepEqual(got.Rows, tc.rows) {
			t.Fatalf("ranked fields %v: %v %v", tc.fields, got, err)
		}
	}
	// Native lookup arrays have no promised order. Keep the two foreign rows
	// aligned when the publisher unwinds them and removes both source IDs.
	foreign := db.Collection("labels")
	if _, err := foreign.InsertMany(t.Context(), []any{bson.M{"_id": 2, "bucket": "east", "name": "Beta"}, bson.M{"_id": 1, "bucket": "east", "name": "Alpha"}}); err != nil {
		t.Fatal(err)
	}
	joined := json.RawMessage(`[{"$match":{"_id":2}},{"$lookup":{"from":"labels","localField":"region","foreignField":"bucket","as":"labels"}},{"$unwind":"$labels"},{"$project":{"_id":0,"region":"$labels.name","amount":"$labels._id"}}]`)
	for _, tc := range []struct {
		field string
		want  [][]any
	}{{"region", [][]any{{"Alpha"}, {"Beta"}}}, {"amount", [][]any{{int64(1)}, {int64(2)}}}} {
		batch, err := DatasetQuery(t.Context(), coll, joined, schema, []string{tc.field}, nil, nil, ChartOrder, false)
		if err != nil || !reflect.DeepEqual(batch.Rows, tc.want) {
			t.Fatalf("joined %s: %v %v", tc.field, batch, err)
		}
	}
	// Dropping the ID first forces the next projection to preserve the captured
	// tie breaker. MongoDB treats nested projection documents as leaf paths.
	for _, projection := range []string{
		`{"$project":{"nested":{"unused":0}}}`,
		`{"$project":{"nested":{"score":1},"region":1}}`,
		`{"$project":{"_id":0,"nested":{"score":{"$add":["$nested.score",0]}},"region":1}}`,
	} {
		projected := json.RawMessage(`[{"$match":{"_id":{"$in":[2,3]}}},{"$project":{"_id":0,"region":1,"nested":{"score":"$amount","unused":"$region"}}},` + projection + `,{"$sort":{"nested.score":-1}}]`)
		got, err := DatasetQuery(t.Context(), coll, projected, []Field{{"region", "TEXT"}, {"nested.score", "NUMBER"}}, []string{"region", "nested.score"}, nil, nil, ChartOrder, false)
		if err != nil || !reflect.DeepEqual(got.Rows, [][]any{{"east", int64(8)}, {"west", int64(8)}}) {
			t.Fatalf("nested projection %s: %v %v", projection, got, err)
		}
	}
	// The scalar HTTP filters compare the native BSON value. Formatting an ID,
	// decimal or timestamp for display does not change its query type or instant.
	scalars := db.Collection("scalars")
	oid := bson.NewObjectID()
	dec, err := bson.ParseDecimal128("1.270")
	if err != nil {
		t.Fatal(err)
	}
	exact := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := scalars.InsertMany(t.Context(), []any{
		bson.M{"_id": "a", "label": oid, "at": exact},
		bson.M{"_id": "b", "label": dec, "at": exact.Add(157 * time.Millisecond)},
	}); err != nil {
		t.Fatal(err)
	}
	typed := []Field{{"_id", "TEXT"}, {"label", "TEXT"}, {"at", "YEAR_MONTH_DAY_SECOND"}}
	for _, tc := range []struct {
		field, value string
		want         [][]any
	}{
		{"label", oid.Hex(), [][]any{}}, {"label", dec.String(), [][]any{}}, {"at", "20260101000000", [][]any{{"a"}}},
	} {
		literal, _ := json.Marshal(tc.value)
		result, err := DatasetQuery(t.Context(), scalars, nil, typed, []string{"_id"}, nil, map[string]json.RawMessage{tc.field: literal}, PipelineOrder, false)
		if err != nil || !reflect.DeepEqual(result.Rows, tc.want) {
			t.Fatalf("BSON scalar comparison %s: %v %v", tc.field, result, err)
		}
	}
	// The schema sample includes the numeric and boolean values. A chart reading
	// the same date window in reverse order encounters them after 100 nulls.
	sparse := db.Collection("sparse")
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	docs = []any{bson.M{"_id": 0, "day": day, "qty": 9, "paid": true}}
	for i := 1; i <= sampleRows; i++ {
		docs = append(docs, bson.M{"_id": i, "day": day, "qty": nil})
	}
	if _, err := sparse.InsertMany(t.Context(), docs); err != nil {
		t.Fatal(err)
	}
	sampled, err := Schema(t.Context(), sparse, json.RawMessage(`[{"$sort":{"_id":1}}]`))
	if err != nil || !slices.Contains(sampled, Field{"qty", "NUMBER"}) || !slices.Contains(sampled, Field{"paid", "BOOLEAN"}) {
		t.Fatalf("schema: %v %v", sampled, err)
	}
	data, err := Query(t.Context(), sparse, json.RawMessage(`[{"$sort":{"_id":-1}}]`), []string{"qty", "paid"}, &DateRange{Field: "day", StartDate: "2026-01-01", EndDate: "2026-01-01"})
	if err != nil || len(data.Rows) != sampleRows+1 || !reflect.DeepEqual(data.Rows[sampleRows], []any{int64(9), true}) {
		t.Fatalf("sparse data: %v %v", data, err)
	}
}
