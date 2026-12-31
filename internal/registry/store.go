package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
	"google.golang.org/api/storage/v1"
)

// All objects are immutable. Separate prefixes allow the website identity to
// create a request without having permission to write a publisher decision.
type Store interface {
	get(context.Context, string, string) (Entry, error)
	create(context.Context, string, Entry) error
	list(context.Context) ([]string, error)
}
type directory string

func Local(dir string) (Store, error) {
	if dir == "" {
		return nil, errors.New("missing private registry directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("use a private directory with mode 0700")
	}
	for _, p := range []string{"requests", "approved", "revoked"} {
		if err := os.MkdirAll(filepath.Join(dir, p), 0700); err != nil {
			return nil, err
		}
	}
	return directory(dir), nil
}
func (d directory) get(_ context.Context, prefix, id string) (Entry, error) {
	data, err := os.ReadFile(filepath.Join(string(d), prefix, id))
	if errors.Is(err, os.ErrNotExist) {
		return Entry{}, ErrUnknown
	}
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	err = json.Unmarshal(data, &e)
	return e, err
}
func (d directory) create(ctx context.Context, prefix string, e Entry) error {
	f, err := os.CreateTemp(string(d), ".new-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(e)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	err = os.Link(f.Name(), filepath.Join(string(d), prefix, e.ID))
	if errors.Is(err, os.ErrExist) {
		return identical(ctx, d, prefix, e)
	}
	return err
}
func (d directory) list(_ context.Context) ([]string, error) {
	dir, err := os.ReadDir(filepath.Join(string(d), "requests"))
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, f := range dir {
		ids = append(ids, f.Name())
	}
	return ids, nil
}
func identical(ctx context.Context, s Store, prefix string, e Entry) error {
	stored, err := s.get(ctx, prefix, e.ID)
	if err != nil {
		return err
	}
	if stored != e {
		return errors.New("registration conflict")
	}
	return nil
}

type bucket struct {
	client *storage.Service
	name   string
}

func Open(ctx context.Context, name, dir string, opts ...option.ClientOption) (Store, error) {
	if (dir == "") == (name == "") {
		return nil, errors.New("choose one registry bucket or private directory")
	}
	if dir != "" {
		return Local(dir)
	}
	client, err := storage.NewService(ctx, opts...)
	if err != nil {
		return nil, errors.New("configure Google application default credentials for the registry bucket")
	}
	return bucket{client, name}, nil
}

func (b bucket) get(ctx context.Context, prefix, id string) (Entry, error) {
	resp, err := b.client.Objects.Get(b.name, prefix+"/"+id).Context(ctx).Download()
	if err != nil {
		var ge *googleapi.Error
		if errors.As(err, &ge) && ge.Code == 404 {
			return Entry{}, ErrUnknown
		}
		return Entry{}, errors.New("registration read failed")
	}
	defer resp.Body.Close()
	var e Entry
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	if err != nil || len(data) > 1024 || json.Unmarshal(data, &e) != nil {
		return Entry{}, errors.New("invalid registry object")
	}
	return e, nil
}
func (b bucket) create(ctx context.Context, prefix string, e Entry) error {
	data, _ := json.Marshal(e)
	_, err := b.client.Objects.Insert(b.name, &storage.Object{Name: prefix + "/" + e.ID, CacheControl: "private, no-store"}).
		Media(bytes.NewReader(data), googleapi.ContentType("application/json")).IfGenerationMatch(0).Context(ctx).Do()
	if err != nil {
		var ge *googleapi.Error
		if errors.As(err, &ge) && (ge.Code == 412 || ge.Code == 403) {
			return identical(ctx, b, prefix, e)
		}
		return errors.New("registration write failed")
	}
	return nil
}
func (b bucket) list(ctx context.Context) ([]string, error) {
	ids := []string{}
	err := b.client.Objects.List(b.name).Prefix("requests/").Fields("nextPageToken", "items/name").Pages(ctx, func(page *storage.Objects) error {
		for _, o := range page.Items {
			ids = append(ids, strings.TrimPrefix(o.Name, "requests/"))
		}
		return nil
	})
	if err != nil {
		return nil, errors.New("registration listing failed")
	}
	return ids, nil
}
