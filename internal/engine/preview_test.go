package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
)

func TestPreviewBoundsOutputAndInfersColumns(t *testing.T) {
	reply := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "test.orders", "firstBatch": bson.A{bson.M{"amount": 42}}}}}
	var limits []int64
	opts := options.Client().SetMonitor(&event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		if e.CommandName == "aggregate" {
			stages, err := e.Command.Lookup("pipeline").Array().Values()
			if err != nil || len(stages) == 0 {
				t.Fatal("expected bounded aggregation")
			}
			limits = append(limits, stages[len(stages)-1].Document().Lookup("$limit").AsInt64())
		}
	}})
	opts.Deployment = drivertest.NewMockDeployment(reply)
	client, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	result, err := Preview(t.Context(), client.Database("test").Collection("orders"), nil, nil)
	if err != nil || !reflect.DeepEqual(result, Result{Fields: []string{"amount"}, Rows: [][]any{{int64(42)}}}) {
		t.Fatalf("unexpected preview %#v, %v", result, err)
	}
	if !reflect.DeepEqual(limits, []int64{sampleRows}) {
		t.Fatalf("unbounded preview: %v", limits)
	}
}

func TestMongoPreviewMatchesPublicationAndChart(t *testing.T) {
	uri := os.Getenv("MLC_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("set MLC_TEST_MONGO_URI to a disposable server")
	}
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	db := client.Database("mlc_preview_" + bson.NewObjectID().Hex())
	defer db.Drop(context.Background())
	coll := db.Collection("orders")
	var docs []any
	for n := 51; n > 0; n-- {
		var value any = n
		if n == 1 {
			value = "mixed"
		}
		docs = append(docs, bson.M{"_id": n, "value": value, "bucket": 1})
	}
	if _, err := coll.InsertMany(t.Context(), docs); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection("labels").InsertMany(t.Context(), []any{
		bson.M{"_id": 2, "bucket": 1, "name": "Beta"}, bson.M{"_id": 1, "bucket": 1, "name": "Alpha"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, pipeline string
		want           Result
	}{
		{"limit", `[{"$limit":1}]`, Result{[]string{"_id", "bucket", "value"}, [][]any{{int64(1), int64(1), "mixed"}}}},
		{"explicit sort", `[{"$sort":{"_id":-1}},{"$limit":1}]`, Result{[]string{"_id", "bucket", "value"}, [][]any{{int64(51), int64(1), int64(51)}}}},
		{"tied sort", `[{"$project":{"_id":0,"bucket":1,"id":"$_id"}},{"$sort":{"bucket":1}},{"$skip":1},{"$limit":1}]`, Result{[]string{"bucket", "id"}, [][]any{{int64(1), int64(2)}}}},
		{"selectors", `[{"$group":{"_id":"$bucket","a":{"$first":"$_id"},"b":{"$last":"$_id"}}}]`, Result{[]string{"_id", "a", "b"}, [][]any{{int64(1), int64(1), int64(51)}}}},
		{"lookup unwind", `[{"$match":{"_id":1}},{"$lookup":{"from":"labels","localField":"bucket","foreignField":"bucket","as":"tags"}},{"$unwind":"$tags"},{"$project":{"_id":0,"name":"$tags.name"}},{"$limit":1}]`, Result{[]string{"name"}, [][]any{{"Alpha"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pipeline := json.RawMessage(tc.pipeline)
			got, err := Preview(t.Context(), coll, pipeline, nil)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("preview: got %#v %v, want %#v", got, err, tc.want)
			}
			fields, err := PublishedSchema(t.Context(), coll, pipeline, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(fields) != len(tc.want.Fields) {
				t.Fatalf("published fields: %v", fields)
			}
			chart, err := DatasetQuery(t.Context(), coll, pipeline, fields, tc.want.Fields, nil, nil, ChartOrder, false)
			if err != nil || !reflect.DeepEqual(chart, tc.want) {
				t.Errorf("chart: got %#v %v, want %#v", chart, err, tc.want)
			}
		})
	}
	t.Run("compare only BSON strings with identical display values", func(t *testing.T) {
		id := bson.NewObjectID()
		typed := db.Collection("typed")
		if _, err := typed.InsertOne(t.Context(), bson.M{"_id": id, "when": bson.DateTime(1234), "textID": id.Hex(), "textWhen": "19700101000001"}); err != nil {
			t.Fatal(err)
		}
		sample, err := WorkspacePreview(t.Context(), typed, nil)
		if err != nil || !reflect.DeepEqual(sample.FilterableFields, []string{"textID", "textWhen"}) {
			t.Fatalf("comparison fields: %v %v", sample, err)
		}
		for _, name := range sample.FilterableFields {
			for i, f := range sample.Fields {
				if f.Name != name {
					continue
				}
				for op, want := range map[string]int{"$eq": 1, "$ne": 0} {
					raw, err := json.Marshal([]any{bson.M{"$match": bson.M{name: bson.M{op: sample.Rows[0][i]}}}})
					if err != nil {
						t.Fatal(err)
					}
					got, err := Preview(t.Context(), typed, raw, nil)
					if err != nil || len(got.Rows) != want {
						t.Fatalf("%s %s: %v %v", name, op, got, err)
					}
				}
			}
		}
	})
	t.Run("text normalization uses full schema sample", func(t *testing.T) {
		pipeline := json.RawMessage(`[{"$sort":{"_id":-1}}]`)
		got, err := Preview(t.Context(), coll, pipeline, []string{"value"})
		if err != nil || len(got.Rows) != previewRows || got.Rows[0][0] != "51" {
			t.Fatalf("mixed preview: %#v %v", got, err)
		}
	})
}

func TestWorkspaceComparisonTypes(t *testing.T) {
	id := bson.NewObjectID()
	docs := []any{bson.M{
		"id": id, "text": id.Hex(), "when": bson.DateTime(1234), "price": bson.Decimal128{},
		"large": int64(1 << 53), "nested": bson.M{"num": 42}, "flag": false, "empty": nil,
		"value": 123, "array": bson.A{1, 2}, "mixed": id.Hex(), "literal.dot": "x",
	}, bson.M{"nested": bson.M{"num": 1.5}, "value": "123", "mixed": id, "flag": nil}}
	sample, err := readPreview(t.Context(), cursor(t, docs...), nil)
	if err != nil || !reflect.DeepEqual(sample.FilterableFields, []string{"flag", "nested.num", "text"}) {
		t.Fatalf("comparison fields: %v %v", sample.FilterableFields, err)
	}
}

func TestPreviewNormalizationBoundaries(t *testing.T) {
	for _, at := range []int{50, 51, 100, 101} {
		t.Run(strconv.Itoa(at), func(t *testing.T) {
			docs := make([]any, sampleRows+1)
			for i := range docs {
				docs[i] = bson.M{"v": i}
			}
			docs[at-1] = bson.M{"v": "mixed"}
			sample, err := readPreview(t.Context(), cursor(t, docs[:sampleRows]...), nil)
			if err != nil || len(sample.Rows) != previewRows || len(sample.Fields) != 1 {
				t.Fatalf("preview: %v %v", sample, err)
			}
			actual, err := readQuery(t.Context(), cursor(t, docs...), []string{"v"})
			if at <= sampleRows {
				if err != nil || sample.Fields[0].Type != "TEXT" || !reflect.DeepEqual(sample.Rows, actual.Rows[:previewRows]) || len(sample.FilterableFields) > 0 {
					t.Fatalf("mixed sample: first=%v, fields=%v, err=%v", sample.Rows[0], sample.Fields, err)
				}
			} else if !errors.Is(err, ErrInvalid) || sample.Fields[0].Type != "NUMBER" || sample.Rows[0][0] != int64(0) {
				t.Fatalf("post-sample drift: first=%v, fields=%v, err=%v", sample.Rows[0], sample.Fields, err)
			}
		})
	}
}

func TestPreviewRejectsOverBudgetSamples(t *testing.T) {
	for _, letter := range []string{"a", "<"} {
		doc := bson.M{"label": strings.Repeat(letter, 720000)}
		result, err := readPreview(t.Context(), cursor(t, doc, doc, doc), nil)
		if !errors.Is(err, ErrLimit) || len(result.Rows) > 0 {
			t.Fatalf("expected no partial rows, got %d: %v", len(result.Rows), err)
		}
	}
}
