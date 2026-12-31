// The publisher runs this command privately. No administrative HTTP endpoints exist.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Hexcss/mongo-looker-connector/internal/registry"
	"golang.org/x/oauth2"
	"google.golang.org/api/option"
)

func openStore(ctx context.Context, bucket, dir string) (registry.Store, error) {
	mode := os.Getenv("MLC_REGISTRY_AUTH")
	if bucket == "" || dir != "" || mode == "" {
		return registry.Open(ctx, bucket, dir)
	}
	account, project := os.Getenv("OPERATOR_ACCOUNT"), os.Getenv("PROJECT_ID")
	if mode != "gcloud" || account == "" || project == "" {
		return nil, fmt.Errorf("set MLC_REGISTRY_AUTH=gcloud with OPERATOR_ACCOUNT and PROJECT_ID, or unset it for application default credentials")
	}
	// Only the private CLI can select a gcloud account. Never persist its token.
	raw, err := exec.CommandContext(ctx, "gcloud", "auth", "print-access-token",
		"--account="+account, "--project="+project, "--quiet").Output()
	token := strings.TrimSpace(string(raw))
	if err != nil || len(strings.Fields(token)) != 1 {
		return nil, fmt.Errorf("could not authenticate the selected publisher with gcloud")
	}
	src := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})
	return registry.Open(ctx, bucket, dir, option.WithTokenSource(src))
}

func run() error {
	bucket := flag.String("bucket", "", "private registry bucket (default credentials or MLC_REGISTRY_AUTH=gcloud)")
	dir := flag.String("dir", "", "private local directory")
	flag.Parse()
	args := flag.Args()
	if len(args) == 0 {
		return fmt.Errorf("use list, approve ID ORIGIN, revoke ID ORIGIN or export")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store, err := openStore(ctx, *bucket, *dir)
	if err != nil {
		return err
	}
	r := registry.Registry{Store: store, DNS: net.DefaultResolver}
	enc := json.NewEncoder(os.Stdout)
	switch args[0] {
	case "list":
		records, err := r.List(ctx)
		if err != nil {
			return err
		}
		return enc.Encode(records)
	case "approve", "revoke":
		if len(args) != 3 {
			return fmt.Errorf("supply the reviewed request ID and exact HTTPS origin")
		}
		if err = r.Decide(ctx, args[1], args[2], args[0] == "approve"); err != nil {
			return err
		}
		fmt.Println("Decision recorded. Rebuild and update the versioned deployment to apply it.")
		return nil
	case "export":
		out, err := r.Approved(ctx)
		if err != nil {
			return err
		}
		return enc.Encode(out)
	default:
		return fmt.Errorf("unknown registry operation")
	}
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
