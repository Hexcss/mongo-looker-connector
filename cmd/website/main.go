// The publisher's public site runs separately from every reporting gateway.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"os"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/admission"
	"github.com/Hexcss/mongo-looker-connector/internal/registry"
)

//go:embed assets pages
var content embed.FS

type config struct {
	Origin, Publisher, Support, Effective, Connector string
}

type page struct {
	config
	Name, Title string
}

func handler(cfg config, reg registry.Registry) http.Handler {
	mux := http.NewServeMux()
	assets, _ := fs.Sub(content, "assets")
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(assets)))
	for name, title := range map[string]string{"home": "MongoDB Reporting | MongoDB to Looker Studio", "register": "Register a gateway", "setup": "Setup guide", "support": "Support", "privacy": "Privacy policy", "terms": "Terms of use"} {
		path := "/" + name
		if name == "home" {
			path = "/{$}"
		}
		tmpl := template.Must(template.ParseFS(content, "pages/base.html", "pages/"+name+".html"))
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			if err := tmpl.ExecuteTemplate(w, "base.html", page{cfg, name, title}); err != nil {
				log.Print("page rendering failed")
			}
		})
	}
	var limit admission.Budget
	mux.HandleFunc("POST /api/registration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		respond := func(code int, v any) { w.WriteHeader(code); _ = json.NewEncoder(w).Encode(v) }
		reject := func(code int, msg string) { respond(code, map[string]string{"error": msg}) }
		mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if r.Header.Get("Origin") != cfg.Origin || r.URL.RawQuery != "" || mt != "application/json" {
			reject(403, "Use the registration page on this site.")
			return
		}
		finish := limit.Begin("registrations", time.Second, 45, 8)
		if finish == nil {
			w.Header().Set("Retry-After", "10")
			reject(429, "Please wait a moment before trying again.")
			return
		}
		defer finish(true)
		var in struct{ Action, Origin, ID string }
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF {
			reject(400, "Check the registration details.")
			return
		}
		origin, err := registry.Origin(in.Origin)
		if err != nil {
			reject(400, "Use a public HTTPS hostname without a path, port, credentials or query.")
			return
		}
		if in.Action == "prepare" {
			e, _ := registry.New(origin)
			if in.ID != "" {
				e, err = registry.Resume(origin, in.ID)
				if err != nil {
					reject(400, "Invalid request reference.")
					return
				}
			}
			respond(200, map[string]any{"id": e.ID, "origin": e.Origin, "name": e.Name(), "txt": e.TXT(), "preview": cfg.Effective == ""})
			return
		}
		if cfg.Effective == "" {
			reject(403, "Registration opens after the publisher approves the policies.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		switch in.Action {
		case "verify":
			err = reg.Submit(ctx, registry.Entry{Origin: origin, ID: in.ID})
		case "status":
		default:
			reject(400, "Choose verify or status.")
			return
		}
		var record registry.Record
		if err == nil {
			record, err = reg.Status(ctx, in.ID)
		}
		switch {
		case errors.Is(err, registry.ErrProof):
			reject(422, "We could not verify the TXT record and public hostname. Check the values and allow time for DNS to update.")
		case errors.Is(err, registry.ErrUnknown) || err == nil && record.Origin != origin:
			reject(404, "No request matches those details. Check the URL and reference.")
		case err != nil:
			reject(503, "Registration is temporarily unavailable. Please retry.")
		default:
			respond(200, record)
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; object-src 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if cfg.Effective == "" {
			w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		}
		if r.URL.Path == "/assets/" {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func run() error {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8094"
	}
	cfg := config{Origin: os.Getenv("SITE_ORIGIN"), Publisher: os.Getenv("SITE_PUBLISHER"), Support: os.Getenv("SITE_SUPPORT"), Effective: os.Getenv("SITE_POLICY_DATE"), Connector: os.Getenv("SITE_CONNECTOR_ID")}
	addr := ":" + port
	if cfg.Origin == "" {
		addr = "127.0.0.1:" + port
		cfg.Origin = "http://" + addr
	} else if o, err := registry.Origin(cfg.Origin); err != nil || o != cfg.Origin {
		return fmt.Errorf("invalid SITE_ORIGIN")
	}
	if cfg.Publisher == "" {
		cfg.Publisher = "Mongo Looker Connector"
	}
	if cfg.Support != "" {
		a, err := mail.ParseAddress(cfg.Support)
		if err != nil || a.Address != cfg.Support {
			return fmt.Errorf("invalid SITE_SUPPORT")
		}
	}
	reg := registry.Registry{DNS: net.DefaultResolver}
	if cfg.Effective != "" {
		d, err := time.Parse(time.DateOnly, cfg.Effective)
		if err != nil || d.After(time.Now()) || cfg.Support == "" || os.Getenv("SITE_PUBLISHER") == "" {
			return fmt.Errorf("provide the publisher, support email and effective policy date")
		}
		reg.Store, err = registry.Open(context.Background(), os.Getenv("REGISTRY_BUCKET"), os.Getenv("REGISTRY_DIR"))
		if err != nil {
			return err
		}
	}
	server := http.Server{Addr: addr, Handler: handler(cfg, reg), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	return server.ListenAndServe()
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
