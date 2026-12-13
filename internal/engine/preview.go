package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Sample includes only those comparison suggestions whose BSON types survive
// JSON round trips. Display types alone cannot distinguish strings from IDs.
type Sample struct {
	Fields           []Field  `json:"fields"`
	Rows             [][]any  `json:"rows"`
	FilterableFields []string `json:"filterableFields"`
}

func chartSample(ctx context.Context, coll *mongo.Collection, pipeline json.RawMessage) (*mongo.Cursor, error) {
	stages, err := parsePipeline(pipeline)
	if err != nil {
		return nil, err
	}
	stages, err = stableChartOrder(stages, nil, coll.Database().Name())
	if err != nil {
		return nil, err
	}
	return aggregateStages(ctx, coll, stages, sampleRows)
}

func WorkspacePreview(ctx context.Context, coll *mongo.Collection, pipeline json.RawMessage) (Sample, error) {
	return preview(ctx, coll, pipeline, nil)
}

// Preview returns at most 50 rows, inferring columns when the caller omits them.
func Preview(ctx context.Context, coll *mongo.Collection, pipeline json.RawMessage, fields []string) (Result, error) {
	sample, err := preview(ctx, coll, pipeline, fields)
	if err != nil {
		return Result{}, err
	}
	names := make([]string, len(sample.Fields))
	for i, f := range sample.Fields {
		names[i] = f.Name
	}
	return Result{Fields: names, Rows: sample.Rows}, nil
}

func preview(ctx context.Context, coll *mongo.Collection, pipeline json.RawMessage, fields []string) (Sample, error) {
	if len(fields) > 0 {
		if err := validateFields(fields); err != nil {
			return Sample{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	cur, err := chartSample(ctx, coll, pipeline)
	if err != nil {
		return Sample{}, err
	}
	defer cur.Close(ctx)
	return readPreview(ctx, cur, fields)
}

func comparableCell(v bson.RawValue, kind string) bool {
	switch v.Type {
	case bson.TypeString, bson.TypeBoolean:
		return true
	case bson.TypeInt32, bson.TypeInt64, bson.TypeDouble:
		return kind == "NUMBER"
	}
	return false
}

// Infer once across the full schema window. Keep only the first previewRows
// values, then normalize them after later documents have resolved mixed types.
func readPreview(ctx context.Context, c *mongo.Cursor, fields []string) (Sample, error) {
	types := map[string]string{}
	for _, name := range fields {
		types[name] = ""
	}
	blocked := map[string]bool{}
	rows := []map[string]any{}
	retained := 0
	err := scan(ctx, c, sampleRows, func(index int, doc map[string]bson.RawValue) error {
		var row map[string]any
		if index < previewRows {
			row = make(map[string]any, len(doc))
			rows = append(rows, row)
		}
		for name, v := range doc {
			old, known := types[name]
			if len(fields) > 0 && !known {
				continue
			}
			kind, value := cell(v)
			if kind != "" && (!comparableCell(v, kind) || old != "" && old != kind) {
				blocked[name] = true
			}
			types[name] = mergeType(old, kind)
			if row != nil {
				if text, ok := value.(string); ok {
					retained += len(text)
					if retained > maxResultBytes {
						return fmt.Errorf("%w: response exceeds 2 MiB", ErrLimit)
					}
				}
				row[name] = value
			}
		}
		if len(types) > maxFields {
			return fmt.Errorf("%w: too many schema fields", ErrLimit)
		}
		return nil
	})
	if err != nil {
		return Sample{}, err
	}
	if len(fields) == 0 {
		fields = slices.Sorted(maps.Keys(types))
	}
	sample := Sample{Fields: make([]Field, len(fields)), Rows: [][]any{}, FilterableFields: []string{}}
	for i, name := range fields {
		kind := types[name]
		sample.Fields[i] = Field{Name: name, Type: displayType(kind)}
		if kind != "" && !blocked[name] && validDatasetPath(name) {
			sample.FilterableFields = append(sample.FilterableFields, name)
		}
	}
	if len(fields) > 0 {
		for _, doc := range rows {
			row := make([]any, len(fields))
			for i, name := range fields {
				row[i] = normalizeCell(types[name], doc[name])
			}
			sample.Rows = append(sample.Rows, row)
		}
	}
	encoded, err := json.Marshal(sample)
	if err != nil {
		return Sample{}, err
	}
	if len(encoded) > maxResultBytes {
		return Sample{}, fmt.Errorf("%w: response exceeds 2 MiB", ErrLimit)
	}
	return sample, ctx.Err()
}
