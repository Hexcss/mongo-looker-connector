package engine

import (
	"encoding/json"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// DimensionFilters describes Looker's AND of OR groups on the pipeline output.
// Each term accepts an exact match against one or more typed scalar literals.
type DimensionFilters [][]DimensionFilter

type DimensionFilter struct {
	Field  string            `json:"field"`
	Type   string            `json:"type"`
	Values []json.RawMessage `json:"values"`
}

type dimensionTerm struct {
	column int
	values []any
	kind   string
}

type dimensionPlan struct {
	fields []string
	groups [][]dimensionTerm
	match  bson.D
}

// visible is the token-scoped published schema. Raw grants cover an entire collection.
func planDimensions(groups DimensionFilters, fields []string, visible map[string]string) (dimensionPlan, error) {
	plan := dimensionPlan{fields: slices.Clone(fields)}
	if len(groups) == 0 {
		return plan, nil
	}
	if len(groups) > 32 {
		return dimensionPlan{}, ErrInvalid
	}
	var and bson.A
	total := 0
	for _, group := range groups {
		if len(group) == 0 {
			return dimensionPlan{}, ErrInvalid
		}
		var or bson.A
		var terms []dimensionTerm
		for _, f := range group {
			total += len(f.Values)
			if !validDatasetPath(f.Field) || len(f.Values) == 0 || total > 128 || (visible != nil && visible[f.Field] != f.Type) {
				return dimensionPlan{}, ErrInvalid
			}
			if f.Type != "TEXT" && f.Type != "NUMBER" && f.Type != "BOOLEAN" {
				return dimensionPlan{}, ErrInvalid
			}
			column := slices.Index(plan.fields, f.Field)
			if column < 0 {
				column = len(plan.fields)
				plan.fields = append(plan.fields, f.Field)
			}
			term := dimensionTerm{column: column, kind: f.Type}
			for _, raw := range f.Values {
				v, err := datasetFilter(f.Type, raw)
				if err != nil {
					return dimensionPlan{}, err
				}
				term.values = append(term.values, v)
			}
			path := "$" + f.Field
			var predicate any = bson.D{{Key: "$in", Value: bson.A{path, bson.D{{Key: "$literal", Value: term.values}}}}}
			if f.Type == "TEXT" {
				// ObjectIds, Decimal128 and mixed columns can render as text. Retain
				// these candidates and compare their actual report representation below.
				typ := bson.D{{Key: "$type", Value: path}}
				ordinary := bson.D{{Key: "$in", Value: bson.A{typ, bson.A{"string", "missing", "null", "undefined"}}}}
				predicate = bson.D{{Key: "$or", Value: bson.A{predicate, bson.D{{Key: "$not", Value: bson.A{ordinary}}}}}}
			}
			or = append(or, predicate)
			terms = append(terms, term)
		}
		and = append(and, bson.D{{Key: "$or", Value: or}})
		plan.groups = append(plan.groups, terms)
	}
	if len(plan.fields) > maxFields {
		return dimensionPlan{}, ErrInvalid
	}
	plan.match = bson.D{{Key: "$match", Value: bson.D{{Key: "$expr", Value: bson.D{{Key: "$and", Value: and}}}}}}
	return plan, nil
}

func (p dimensionPlan) result(r Result, fields []string) Result {
	if len(p.groups) == 0 {
		return r
	}
	rows := r.Rows[:0]
	for _, row := range r.Rows {
		matches := true
		for _, group := range p.groups {
			if !slices.ContainsFunc(group, func(term dimensionTerm) bool { return term.matches(row[term.column]) }) {
				matches = false
				break
			}
		}
		if matches {
			rows = append(rows, row[:len(fields)])
		}
	}
	return Result{Fields: fields, Rows: rows}
}

// Keep the same representation as Apps Script's String(JSON number) for mixed TEXT columns.
func scalarText(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	b, _ := json.Marshal(value) // cell supplies only finite JSON scalar values
	if string(b) == "-0" {
		return "0"
	}
	return string(b)
}

func (term dimensionTerm) matches(value any) bool {
	if value == nil {
		return false
	}
	if term.kind == "TEXT" {
		value = scalarText(value)
	} else if n, ok := value.(int64); ok {
		value = float64(n)
	}
	return slices.Contains(term.values, value)
}
