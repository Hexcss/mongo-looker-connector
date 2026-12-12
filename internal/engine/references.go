package engine

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

// Cross-database joins are for reference data. Limit the sum for all stages
// before including the foreign documents in the base database's aggregation.
const maxReferenceRows = 512
const maxReferenceBytes = 1 << 20

func lookupArg(doc bson.D, key string) any {
	for _, e := range doc {
		if e.Key == key {
			return e.Value
		}
	}
	return nil
}

func referenceRead(limit int) mongo.Pipeline {
	return mongo.Pipeline{bson.D{{Key: "$limit", Value: int64(limit + 1)}}}
}

type referenceDatabasesKey struct{}
type ReferenceDatabase struct {
	Database   *mongo.Database
	Preference *readpref.ReadPref
	Timeout    time.Duration
}

// WithReferenceDatabases binds operator-configured endpoints for providers
// that issue one hostname per database. The gateway authorizes each namespace.
func WithReferenceDatabases(ctx context.Context, databases map[string]ReferenceDatabase) context.Context {
	return context.WithValue(ctx, referenceDatabasesKey{}, databases)
}

type referenceReadPlan struct {
	collection *mongo.Collection
	endpoint   ReferenceDatabase
	pipeline   mongo.Pipeline
}

func (ref ReferenceDatabase) operationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ref.Timeout > 0 {
		return context.WithTimeout(ctx, ref.Timeout)
	}
	return context.WithCancel(ctx)
}

type referenceBudget struct{ rows, bytes int }

func (read referenceReadPlan) load(parent context.Context, remaining *referenceBudget) (bson.A, error) {
	ctx, cancel := read.endpoint.operationContext(parent)
	defer cancel()
	cursor, err := read.collection.Aggregate(ctx, read.pipeline, options.Aggregate().SetAllowDiskUse(false).SetBatchSize(32))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	docs := bson.A{}
	for cursor.Next(ctx) {
		remaining.bytes -= len(cursor.Current)
		remaining.rows--
		if remaining.rows < 0 || remaining.bytes < 0 {
			return nil, &PipelineError{Reason: "reference_limit", cause: ErrLimit}
		}
		docs = append(docs, append(bson.Raw(nil), cursor.Current...))
	}
	if err := cursor.Err(); err != nil {
		return nil, err
	}
	// The driver returns reference documents in natural order. A stable order
	// makes an unwound join repeatable across independent chart field batches.
	slices.SortFunc(docs, func(a, b any) int {
		left, right := a.(bson.Raw).Lookup("_id"), b.(bson.Raw).Lookup("_id")
		if byType := cmp.Compare(left.Type, right.Type); byType != 0 {
			return byType
		}
		return bytes.Compare(left.Value, right.Value)
	})
	return docs, nil
}

// Each foreign collection is read through the authorized source client. The
// native aggregate still performs all grouping, filtering and sorting after
// enrichment. Literal quoting keeps BSON field values as data.
func prepareReferences(ctx context.Context, coll *mongo.Collection, stages mongo.Pipeline) ([]referenceReadPlan, error) {
	remaining := referenceBudget{rows: maxReferenceRows, bytes: maxReferenceBytes}
	var reads []referenceReadPlan
	for i, stage := range stages {
		if stage[0].Key != "$lookup" {
			continue
		}
		args := stage[0].Value.(bson.D)
		target, _ := lookupTarget(lookupArg(args, "from"))
		if target.Database == "" {
			continue
		}
		if target.Database == coll.Database().Name() {
			for j := range args {
				if args[j].Key == "from" {
					args[j].Value = target.Collection
				}
			}
			continue
		}
		endpoint := ReferenceDatabase{Database: coll.Database().Client().Database(target.Database)}
		if endpoints, ok := ctx.Value(referenceDatabasesKey{}).(map[string]ReferenceDatabase); ok {
			endpoint = endpoints[target.Database]
			if endpoint.Database == nil {
				return nil, ErrInvalid
			}
		}
		read := referenceReadPlan{collection: endpoint.Database.Collection(target.Collection), endpoint: endpoint, pipeline: referenceRead(remaining.rows)}
		docs, err := read.load(ctx, &remaining)
		if err != nil {
			return nil, err
		}
		reads = append(reads, read)
		local := "$" + lookupArg(args, "localField").(string)
		key := "$$ref." + lookupArg(args, "foreignField").(string)
		scalars := bson.A{"int", "long", "double", "decimal", "string", "objectId", "date", "bool"}
		validType := bson.D{{Key: "$in", Value: bson.A{bson.D{{Key: "$type", Value: local}}, scalars}}}
		equal := bson.D{{Key: "$eq", Value: bson.A{local, key}}}
		filter := bson.D{{Key: "$filter", Value: bson.D{
			{Key: "input", Value: bson.D{{Key: "$literal", Value: docs}}},
			{Key: "as", Value: "ref"},
			{Key: "cond", Value: bson.D{{Key: "$and", Value: bson.A{validType, equal}}}},
		}}}
		stages[i] = bson.D{{Key: "$addFields", Value: bson.D{{Key: lookupArg(args, "as").(string), Value: filter}}}}
	}
	return reads, nil
}

func expandReferences(ctx context.Context, coll *mongo.Collection, stages mongo.Pipeline) (mongo.Pipeline, error) {
	_, err := prepareReferences(ctx, coll, stages)
	return stages, err
}
