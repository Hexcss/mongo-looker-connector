package engine

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/drivertest"
)

func TestDimensionFiltersComposeWithPipelineAndSourceDates(t *testing.T) {
	groups := DimensionFilters{
		{{"profile.region", "TEXT", []json.RawMessage{json.RawMessage(`"$North"`)}}, {"state", "TEXT", []json.RawMessage{json.RawMessage(`"active"`)}}},
		{{"amount", "NUMBER", []json.RawMessage{json.RawMessage("42"), json.RawMessage("45")}}},
	}
	// Include extra Mongo candidates, as a non-simple collation can match case-insensitively.
	batch := bson.A{
		bson.M{"id": 1, "profile": bson.M{"region": "$North"}, "amount": 42},
		bson.M{"id": 2, "state": "active", "amount": 45},
		bson.M{"id": 3, "profile": bson.M{"region": "$north"}, "amount": 42},
		bson.M{"id": 4, "state": "active", "amount": 0},
	}
	reply := bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "test.orders", "firstBatch": batch}}}
	var command bson.Raw
	opts := options.Client().SetMonitor(&event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		if e.CommandName == "aggregate" {
			command = append(bson.Raw(nil), e.Command...)
		}
	}})
	opts.Deployment = drivertest.NewMockDeployment(reply)
	client, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	res, err := Query(t.Context(), client.Database("test").Collection("orders"), json.RawMessage(`[{"$project":{"profile":1,"id":1,"amount":1,"state":1}}]`), []string{"id"}, &DateRange{"created", "2026-01-03", "2026-02-01"}, groups...)
	if err != nil || !reflect.DeepEqual(res, Result{[]string{"id"}, [][]any{{int64(1)}, {int64(2)}}}) {
		t.Fatalf("rows %#v / %v", res, err)
	}
	stages, err := command.Lookup("pipeline").Array().Values()
	if err != nil || len(stages) != 4 {
		t.Fatalf("unexpected command %v", command)
	}
	if stages[0].Document().Lookup("$match", "created").Type == 0 || stages[1].Document().Lookup("$project").Type == 0 || stages[3].Document().Lookup("$limit").Type == 0 {
		t.Fatal(command)
	}
	ands, _ := stages[2].Document().Lookup("$match", "$expr", "$and").Array().Values()
	ors, _ := ands[0].Document().Lookup("$or").Array().Values()
	if len(ands) != 2 || len(ors) != 2 {
		t.Fatal(command)
	}
}

func TestDimensionFiltersValidateFieldsAndLiterals(t *testing.T) {
	visible := map[string]string{"region": "TEXT", "total": "NUMBER"}
	for _, invalid := range []DimensionFilter{
		{"missing", "TEXT", []json.RawMessage{json.RawMessage(`"hidden"`)}},
		{"region", "NUMBER", []json.RawMessage{json.RawMessage("2")}},
		{"region", "TEXT", []json.RawMessage{json.RawMessage(`{"$ne":"x"}`)}},
		{"total", "NUMBER", []json.RawMessage{json.RawMessage(`"2"`)}},
		{"region", "TEXT", nil},
		{"$expr", "TEXT", []json.RawMessage{json.RawMessage(`"a"`)}},
	} {
		if _, err := planDimensions(DimensionFilters{{invalid}}, []string{"region"}, visible); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted %v: %v", invalid, err)
		}
	}
}

func TestMixedNumberTextUsesSameRepresentationWithAndWithoutDimensionFilter(t *testing.T) {
	makeReply := func(batch bson.A) bson.D {
		return bson.D{{Key: "ok", Value: 1}, {Key: "cursor", Value: bson.M{"id": int64(0), "ns": "test.orders", "firstBatch": batch}}}
	}
	opts := options.Client()
	opts.Deployment = drivertest.NewMockDeployment(
		makeReply(bson.A{bson.M{"v": 1e6}, bson.M{"v": "name"}}),
		makeReply(bson.A{bson.M{"v": 1e6}}),
	)
	client, err := mongo.Connect(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	c := client.Database("test").Collection("orders")
	all, err := Query(t.Context(), c, nil, []string{"v"}, nil)
	if err != nil || !reflect.DeepEqual(all.Rows, [][]any{{"1000000"}, {"name"}}) {
		t.Fatalf("unfiltered %#v %v", all, err)
	}
	groups := DimensionFilters{{{"v", "TEXT", []json.RawMessage{json.RawMessage(`"1000000"`)}}}}
	filtered, err := Query(t.Context(), c, nil, []string{"v"}, nil, groups...)
	if err != nil || len(filtered.Rows) != 1 || scalarText(filtered.Rows[0][0]) != all.Rows[0][0] {
		t.Fatalf("filtered %#v %v", filtered, err)
	}
}
