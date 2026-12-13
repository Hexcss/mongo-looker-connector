package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/Hexcss/mongo-looker-connector/internal/control"
	"github.com/Hexcss/mongo-looker-connector/internal/engine"
)

func reportConnectionID(id string) bool {
	return connectionID.MatchString(id) || id == control.DatasetConnection
}

// Only administrators receive the publisher's pipeline and physical namespace.
type datasetInfo struct {
	control.Dataset
	GrantRevision string `json:"grantRevision,omitempty"`
	PipelineText  string `json:"pipelineText"`
}

func describeDataset(d control.Dataset) datasetInfo {
	return datasetInfo{Dataset: d, PipelineText: string(d.Pipeline)}
}

func (s *Server) adminDatasets(w http.ResponseWriter, r *http.Request) {
	records, err := s.admin.store.Datasets(r.Context())
	if err != nil {
		controlError(w, err)
		return
	}
	if currentAccount(r).Role == control.RoleViewer {
		items := make([]map[string]string, 0, len(records))
		for _, d := range records {
			items = append(items, map[string]string{"id": d.ID})
		}
		reply(w, 200, map[string]any{"datasets": items})
		return
	}
	var sources map[string]control.Connection
	if currentAccount(r).Role == control.RoleOwner && len(records) != 0 {
		sources, err = s.grantSources(r.Context())
		if err != nil {
			controlError(w, err)
			return
		}
	}
	items := make([]datasetInfo, 0, len(records))
	for _, d := range records {
		item := describeDataset(d)
		if c, ok := sources[d.ConnectionID]; ok && authorizePipeline(c.Databases, d.Database, d.Collection, d.Pipeline) == nil {
			item.GrantRevision = datasetGrantRevision(c, d)
		}
		items = append(items, item)
	}
	reply(w, 200, map[string]any{"datasets": items})
}

type publicationCase struct {
	ReportFields     []string                   `json:"reportFields"`
	DateRange        *engine.DateRange          `json:"dateRange"`
	Filters          map[string]json.RawMessage `json:"filters"`
	DimensionFilters engine.DimensionFilters    `json:"dimensionFilters"`
}

func (s *Server) validatePublication(w http.ResponseWriter, r *http.Request) {
	var in struct {
		control.Dataset
		publicationCase
	}
	if !adminBody(w, r, &in) {
		return
	}
	result, ok := s.checkPublication(w, r, &in.Dataset, in.publicationCase)
	if ok {
		reply(w, http.StatusOK, result)
	}
}

func publicationError(w http.ResponseWriter, ctx context.Context, err error) {
	if errors.Is(err, engine.ErrLimit) {
		if !pipelineFailure(w, err) {
			fail(w, http.StatusRequestEntityTooLarge, "limit_exceeded", "Group or filter the pipeline to at most 1,000 rows. Project fewer fields to fit 1 MiB per row and 2 MiB per response. No partial result was accepted.")
		}
		return
	}
	operationError(w, ctx, err)
}

// Always run an uncached chart over every published field. A narrower test
// case must not hide a bad type or an overflow outside the chosen date range.
func (s *Server) checkPublication(w http.ResponseWriter, r *http.Request, d *control.Dataset, test publicationCase) (map[string]any, bool) {
	if !connectionID.MatchString(d.ID) || !connectionID.MatchString(d.ConnectionID) || !validName(d.Database) ||
		!validName(d.Collection) || len(d.Pipeline) == 0 || d.Pipeline[0] != '[' {
		invalidRequest(w)
		return nil, false
	}
	if err := engine.ValidateDataset(d.Pipeline, d.Fields); err != nil {
		if !pipelineFailure(w, err) {
			fail(w, http.StatusBadRequest, "invalid_request", "Declare a unique name and a supported scalar type for each output field. Avoid overlapping field paths.")
		}
		return nil, false
	}
	names := make([]string, len(d.Fields))
	for i, f := range d.Fields {
		names[i] = f.Name
	}
	if test.ReportFields == nil {
		test.ReportFields = names
	}
	if err := engine.ValidateDatasetQuery(d.Fields, test.ReportFields, test.DateRange, test.Filters, test.DimensionFilters...); err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", "Choose published fields and matching filter types. Use an ordered date range on a date field.")
		return nil, false
	}
	// Fail stale requests before querying MongoDB. SaveDataset still checks
	// the revision atomically in case another publisher wins during the probe.
	current, err := s.admin.store.GetDataset(r.Context(), d.ID)
	if err == nil && (d.Revision == "" || d.Revision != current.Revision) {
		err = control.ErrConflict
	}
	if errors.Is(err, control.ErrNotFound) && d.Revision == "" {
		err = nil
	}
	if err != nil {
		controlError(w, err)
		return nil, false
	}
	source, err := s.record(r.Context(), d.ConnectionID)
	if err != nil {
		controlError(w, err)
		return nil, false
	}
	if err := authorizePipeline(source.Databases, d.Database, d.Collection, d.Pipeline); err != nil {
		controlError(w, err)
		return nil, false
	}
	d.SourceGeneration = source.Generation
	db, closeClient, err := s.openRecord(r.Context(), source, source.Databases)
	if err != nil {
		controlError(w, err)
		return nil, false
	}
	defer closeClient()
	ctx, cancel := db.operationContext(r.Context(), d.Database)
	defer cancel()
	coll := db.database(d.Database).Collection(d.Collection)
	result, err := engine.DatasetQuery(ctx, coll, d.Pipeline, d.Fields, names, nil, nil, engine.ChartOrder, false)
	if err != nil {
		publicationError(w, ctx, err)
		return nil, false
	}
	// Sparse columns and empty datasets are legal. Tell the publisher which
	// types could not be verified, without returning any source values.
	missing := []string{}
	if len(result.Rows) > 0 {
		for i, name := range names {
			if !slices.ContainsFunc(result.Rows, func(row []any) bool { return row[i] != nil }) {
				missing = append(missing, name)
			}
		}
	}
	if test.DateRange != nil || len(test.Filters) != 0 || len(test.DimensionFilters) != 0 || !slices.Equal(names, test.ReportFields) {
		result, err = engine.DatasetQuery(ctx, coll, d.Pipeline, d.Fields, test.ReportFields, test.DateRange, test.Filters, engine.ChartOrder, false, test.DimensionFilters...)
		if err != nil {
			publicationError(w, ctx, err)
			return nil, false
		}
	}
	return map[string]any{"valid": true, "rowCount": len(result.Rows), "empty": len(result.Rows) == 0,
		"reportFields": result.Fields, "missingFields": missing}, true
}

func (s *Server) saveDataset(w http.ResponseWriter, r *http.Request) {
	var d control.Dataset
	if !adminBody(w, r, &d) {
		return
	}
	create := r.Method == "POST"
	if !create {
		id := r.PathValue("id")
		if d.ID != "" && d.ID != id {
			invalidRequest(w)
			return
		}
		d.ID = id
	}
	if create != (d.Revision == "") {
		invalidRequest(w)
		return
	}
	if _, ok := s.checkPublication(w, r, &d, publicationCase{}); !ok {
		return
	}
	record, err := s.admin.store.SaveDataset(r.Context(), d)
	if err != nil {
		controlError(w, err)
		return
	}
	status := http.StatusOK
	if create {
		status = http.StatusCreated
	}
	auditSuccess(r, record.ID, record.Revision)
	reply(w, status, describeDataset(record))
}

func (s *Server) deleteDataset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision string `json:"revision"`
	}
	if !adminBody(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if !connectionID.MatchString(id) || in.Revision == "" {
		invalidRequest(w)
		return
	}
	if err := s.admin.store.DeleteDataset(r.Context(), id, in.Revision); err != nil {
		controlError(w, err)
		return
	}
	auditSuccess(r, id, in.Revision)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) datasetSource(ctx context.Context, d control.Dataset) (control.Connection, error) {
	c, err := s.record(ctx, d.ConnectionID)
	if err != nil {
		return c, err
	}
	if c.Generation != d.SourceGeneration {
		return control.Connection{}, control.ErrNotFound
	}
	// A dataset grant gives access to the published output only. The source's
	// live allowlist remains authoritative for all underlying namespaces.
	return c, authorizePipeline(c.Databases, d.Database, d.Collection, d.Pipeline)
}

func (s *Server) datasetGrant(ctx context.Context, scope scope) (control.Grant, error) {
	if !connectionID.MatchString(scope.DatasetID) || scope.ConnectionID != "" || scope.Database != "" || scope.Collection != "" || len(scope.Fields) == 0 {
		return control.Grant{}, control.ErrInvalid
	}
	d, err := s.admin.store.GetDataset(ctx, scope.DatasetID)
	if err != nil {
		return control.Grant{}, err
	}
	c, err := s.datasetSource(ctx, d)
	if err != nil {
		return control.Grant{}, err
	}
	if scope.GrantRevision == "" || scope.GrantRevision != datasetGrantRevision(c, d) {
		return control.Grant{}, control.ErrConflict
	}
	if err = engine.ValidateDatasetQuery(d.Fields, scope.Fields, nil, nil); err != nil {
		return control.Grant{}, control.ErrInvalid
	}
	return control.Grant{ConnectionID: control.DatasetConnection, Database: control.DatasetDatabase, Collection: d.ID,
		Generation: d.Revision, Fields: scope.Fields}, nil
}

type datasetView struct {
	dataset control.Dataset
	source  control.Connection
	fields  []engine.Field
}

func (s *Server) datasetView(ctx context.Context, id string, t *control.Token) (datasetView, error) {
	var view datasetView
	if s.admin == nil || !connectionID.MatchString(id) {
		return view, control.ErrNotFound
	}
	var grant control.Grant
	if t != nil {
		idx := slices.IndexFunc(t.Grants, func(g control.Grant) bool {
			return g.ConnectionID == control.DatasetConnection && g.Database == control.DatasetDatabase && g.Collection == id
		})
		if idx < 0 {
			return view, control.ErrNotFound
		}
		grant = t.Grants[idx]
	}
	d, err := s.admin.store.GetDataset(ctx, id)
	if err != nil {
		return view, err
	}
	fields := d.Fields
	if t != nil {
		if grant.Generation != d.Revision || len(grant.Fields) == 0 {
			return view, control.ErrNotFound
		}
		fields = make([]engine.Field, 0, len(grant.Fields))
		for _, f := range d.Fields {
			if slices.Contains(grant.Fields, f.Name) {
				fields = append(fields, f)
			}
		}
		if len(fields) != len(grant.Fields) {
			return view, control.ErrNotFound
		}
	}
	source, err := s.datasetSource(ctx, d)
	if err != nil {
		return view, err
	}
	return datasetView{d, source, fields}, nil
}

func (s *Server) visibleDatasets(r *http.Request) ([]string, error) {
	names := []string{}
	if s.admin == nil {
		return names, nil
	}
	ctx := r.Context()
	if t := reportToken(r); t != nil {
		for _, g := range t.Grants {
			if g.ConnectionID != control.DatasetConnection {
				continue
			}
			if _, err := s.datasetView(ctx, g.Collection, t); err != nil {
				if errors.Is(err, control.ErrNotFound) {
					continue
				}
				return nil, err
			}
			names = append(names, g.Collection)
		}
	} else {
		records, err := s.admin.store.Datasets(ctx)
		if err != nil {
			return nil, err
		}
		for _, d := range records {
			if _, err := s.datasetSource(ctx, d); err != nil {
				if errors.Is(err, control.ErrNotFound) {
					continue
				}
				return nil, err
			}
			names = append(names, d.ID)
		}
	}
	slices.Sort(names)
	return names, nil
}

func (s *Server) datasetNamespaces(w http.ResponseWriter, r *http.Request, databases bool) {
	names, err := s.visibleDatasets(r)
	if err != nil {
		controlError(w, err)
		return
	}
	if len(names) == 0 {
		notConfigured(w)
		return
	}
	if databases {
		reply(w, 200, map[string][]string{"databases": {control.DatasetDatabase}})
		return
	}
	reply(w, 200, map[string][]string{"collections": names})
}

// The connector appends an _id sort for deterministic ordering across field batches.
// A reporting client can otherwise only run the administrator's published pipeline.
func datasetSort(pipeline json.RawMessage) (bool, error) {
	if len(pipeline) == 0 {
		return false, nil
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, pipeline); err != nil {
		return false, engine.ErrInvalid
	}
	switch compact.String() {
	case "[]":
		return false, nil
	case `[{"$sort":{"_id":1}}]`:
		return true, nil
	default:
		return false, engine.ErrInvalid
	}
}

func (s *Server) datasetReport(w http.ResponseWriter, r *http.Request, req reportRequest) {
	if req.database != control.DatasetDatabase {
		notConfigured(w)
		return
	}
	token := reportToken(r)
	view, err := s.datasetView(r.Context(), req.collection, token)
	if err != nil {
		controlError(w, err)
		return
	}
	sortByID, err := datasetSort(req.pipeline)
	chartOrder := req.chartOrder != nil && *req.chartOrder
	if err != nil || (chartOrder && sortByID) {
		invalidRequest(w)
		return
	}
	preview := r.Pattern == "POST /api/v1/admin/preview"
	order := engine.PipelineOrder
	if sortByID {
		order = engine.IDOrder
	} else if preview || chartOrder {
		order = engine.ChartOrder
	}
	schema := r.Pattern == "POST /api/v1/schema"
	if (schema || preview) && len(req.fields) == 0 {
		for _, f := range view.fields {
			req.fields = append(req.fields, f.Name)
		}
	}
	if err := engine.ValidateDatasetQuery(view.fields, req.fields, req.dateRange, req.filters, req.dimensions...); err != nil {
		operationError(w, r.Context(), err)
		return
	}
	if schema {
		if req.filters != nil {
			invalidRequest(w)
			return
		}
		reply(w, 200, map[string]any{"fields": view.fields, "stableChartOrder": true})
		return
	}
	// Check the pinned credential exactly once, including on result hits.
	// A warm driver does not issue a MongoDB command until a miss below.
	source, closeClient, err := s.openRecord(r.Context(), view.source, view.source.Databases)
	if err != nil {
		controlError(w, err)
		return
	}
	defer closeClient()
	var key [32]byte
	if !preview {
		// All authorization, field validation and current source checks above run
		// on both cache hits and misses. Separate tokens never share a result.
		principal := "admin"
		if token != nil {
			principal = "token:" + token.ID
			if token.MCP {
				principal = "mcp:" + token.ID
			}
		}
		keyData, err := json.Marshal([]any{principal, view.dataset.ID, view.dataset.Revision, view.source.Generation, view.source.Revision, source.credential,
			view.fields, req.fields, req.dateRange, req.filters, req.dimensions, order})
		if err != nil {
			invalidRequest(w)
			return
		}
		key = sha256.Sum256(keyData)
		if data := s.admin.cache.get(key); data != nil {
			writeDatasetResult(w, data, "HIT")
			return
		}
	}
	d := view.dataset
	ctx, cancel := source.operationContext(r.Context(), d.Database)
	defer cancel()
	result, err := engine.DatasetQuery(ctx, source.database(d.Database).Collection(d.Collection), d.Pipeline,
		view.fields, req.fields, req.dateRange, req.filters, order, preview, req.dimensions...)
	if err != nil {
		operationError(w, ctx, err)
		return
	}
	if preview {
		reply(w, 200, result)
		return
	}
	data, err := json.Marshal(result)
	if err != nil {
		fail(w, 500, "encoding_error", "Unable to encode the response.")
		return
	}
	s.admin.cache.put(key, data)
	writeDatasetResult(w, data, "MISS")
}

func writeDatasetResult(w http.ResponseWriter, data []byte, status string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-MLC-Cache", status)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
