package registry

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/option"
	"google.golang.org/api/storage/v1"
)

func TestCloudObjectStorageContract(t *testing.T) {
	ctx := t.Context()
	e, err := New("https://reports.company.com")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the generated Storage client, including conditional upload and
	// pagination. A missing tombstone is different from an unreadable decision.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST":
			multipart, err := io.ReadAll(r.Body)
			if err != nil || q.Get("ifGenerationMatch") != "0" || !strings.Contains(string(multipart), `"name":"requests/`+e.ID+`"`) {
				t.Errorf("missing condition or wrong path %s", r.URL.String())
			}
			w.WriteHeader(http.StatusPreconditionFailed)
			fmt.Fprint(w, `{"error":{"code":412}}`)
		case strings.HasSuffix(r.URL.Path, "/requests/"+e.ID):
			_ = json.NewEncoder(w).Encode(e)
		case strings.HasSuffix(r.URL.Path, "/revoked/"+e.ID):
			w.WriteHeader(404)
			fmt.Fprint(w, `{"error":{"code":404}}`)
		case strings.HasSuffix(r.URL.Path, "/approved/"+e.ID):
			w.WriteHeader(403)
			fmt.Fprint(w, `{"error":{"code":403}}`)
		case q.Get("prefix") == "requests/":
			if q.Get("pageToken") == "" {
				fmt.Fprint(w, `{"nextPageToken":"more"}`)
				return
			}
			fmt.Fprintf(w, `{"items":[{"name":"requests/%s"}]}`, e.ID)
		default:
			t.Error("unexpected request")
			http.Error(w, "unknown", 400)
		}
	}))
	defer srv.Close()
	client, err := storage.NewService(ctx, option.WithoutAuthentication(), option.WithEndpoint(srv.URL+"/storage/v1/"))
	if err != nil {
		t.Fatal(err)
	}
	b := bucket{client: client, name: "test-bucket"}
	if err = b.create(ctx, "requests", e); err != nil {
		t.Fatal(err)
	}
	if ids, err := b.list(ctx); err != nil || len(ids) != 1 || ids[0] != e.ID {
		t.Fatal("did not read second page", err)
	}
	r := Registry{Store: b}
	if _, err = r.Status(ctx, e.ID); err == nil || err == ErrUnknown {
		t.Fatal("access failure misreported as missing")
	}
}
