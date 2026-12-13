package engine

import (
	"bytes"
	"slices"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Each field batch must visit the same rows in the same order. Keep the
// publisher's sort keys first, using a source/group ID and unwind positions
// to order ties. Capture the identity before a projection can remove it.
func stableChartOrder(stages mongo.Pipeline, fields []Field, database string) (mongo.Pipeline, error) {
	encoded, err := bson.Marshal(bson.D{{Key: "pipeline", Value: stages}, {Key: "schema", Value: fields}})
	if err != nil {
		return nil, err
	}
	private := "__mlcOrder"
	// Discovery has no schema to check for collisions with source columns.
	if fields == nil {
		private += bson.NewObjectID().Hex()
	}
	for i := 1; bytes.Contains(encoded, []byte(private)); i++ {
		private = "__mlcOrder" + strconv.Itoa(i)
	}
	index := private + "Index"
	identity := "_id"
	ordered := false
	var out mongo.Pipeline
	set := func(name string, value any) {
		out = append(out, bson.D{{Key: "$addFields", Value: bson.D{{Key: name, Value: value}}}})
	}
	ensureOrder := func() {
		if !ordered {
			out = append(out, bson.D{{Key: "$sort", Value: bson.D{{Key: identity, Value: 1}}}})
			ordered = true
		}
	}
	for i, stage := range stages {
		op, value := stage[0].Key, stage[0].Value
		doc, _ := value.(bson.D)
		switch op {
		case "$group", "$count":
			if op == "$group" && slices.ContainsFunc(doc, func(e bson.E) bool {
				acc, _ := e.Value.(bson.D)
				return len(acc) > 0 && (acc[0].Key == "$first" || acc[0].Key == "$last")
			}) {
				ensureOrder()
			}
			identity, ordered = "_id", op == "$count"
		case "$skip", "$limit":
			ensureOrder()
		case "$sort":
			if lookupArg(doc, identity) == nil {
				if len(doc) >= 32 {
					return nil, &PipelineError{Stage: i + 1, Reason: "chart_sort_keys", cause: ErrInvalid}
				}
				stage = bson.D{{Key: op, Value: append(slices.Clone(doc), bson.E{Key: identity, Value: 1})}}
			}
			ordered = true
		case "$unwind":
			// MongoDB emits array elements in index order for each incoming row.
			set(private, "$"+identity)
			out = append(out, bson.D{{Key: op, Value: bson.D{{Key: "path", Value: value}, {Key: "includeArrayIndex", Value: index}}}})
			set(private, bson.D{{Key: "parent", Value: "$" + private}, {Key: "index", Value: "$" + index}})
			identity = private
			continue
		case "$lookup", "$set", "$addFields", "$unset", "$project":
			// An exclusion projection implicitly keeps internal fields. Inclusion
			// projections must explicitly pass the captured identity through.
			if identity == "_id" && changesID(op, value, doc) {
				set(private, "$_id")
				identity = private
			}
			if op == "$project" && identity == private && inclusionProject(doc) {
				stage = bson.D{{Key: op, Value: append(slices.Clone(doc), bson.E{Key: private, Value: 1})}}
			}
		}
		out = append(out, stage)
		if op == "$lookup" {
			// A join's foreign matches may arrive in different orders across
			// requests. Stabilize the array before user expressions or unwind.
			target, _ := lookupTarget(lookupArg(doc, "from"))
			if target.Database != "" && target.Database != database {
				continue
			}
			path := lookupArg(doc, "as").(string)
			set(path, bson.D{{Key: "$sortArray", Value: bson.D{{Key: "input", Value: "$" + path}, {Key: "sortBy", Value: bson.D{{Key: "_id", Value: 1}}}}}})
		}
	}
	ensureOrder()
	if fields == nil && identity == private {
		// Discovery reads whole documents instead of projecting declared fields.
		out = append(out, bson.D{{Key: "$project", Value: bson.D{{Key: private, Value: 0}, {Key: index, Value: 0}}}})
	}
	return out, nil
}

func inclusionProject(project bson.D) bool {
	for _, e := range project {
		if (e.Key != "_id" || len(project) == 1) && includesProjectionValue(e.Value) {
			return true
		}
	}
	return false
}

// A nested projection uses the same include/exclude flags as a dotted path.
// An expression document (such as $add) computes a field even with zero inputs.
func includesProjectionValue(value any) bool {
	if doc, ok := value.(bson.D); ok {
		return len(doc) > 0 && (strings.HasPrefix(doc[0].Key, "$") || slices.ContainsFunc(doc, func(e bson.E) bool {
			return includesProjectionValue(e.Value)
		}))
	}
	return value != int64(0) && value != float64(0) && value != false
}

func changesID(op string, value any, doc bson.D) bool {
	touches := func(path string) bool { return path == "_id" || strings.HasPrefix(path, "_id.") }
	switch op {
	case "$lookup":
		path, _ := lookupArg(doc, "as").(string)
		return touches(path)
	case "$unset":
		if path, ok := value.(string); ok {
			return touches(path)
		}
		return slices.ContainsFunc(value.(bson.A), func(v any) bool { return touches(v.(string)) })
	default:
		for _, e := range doc {
			if touches(e.Key) && !(op == "$project" && e.Key == "_id" && (e.Value == int64(1) || e.Value == true)) {
				return true
			}
		}
		return false
	}
}
