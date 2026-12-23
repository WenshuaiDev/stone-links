// This command is only built in disposable test contexts. Imports of the
// selected packages live in the corresponding composition files.
package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"stone-links/server/internal/app"
	build "stone-links/server/internal/assembly"
	in "stone-links/server/internal/modules/identity/port/inbound"
	"stone-links/server/tests/fixtures/support"
)

var selected []support.Module
var product = build.Selected

func assemble() (app.Assembly, error) {
	assembly := product()
	for _, unit := range selected {
		handlers := map[string]app.Handler{}
		for rpc, h := range unit.Methods {
			handlers[rpc] = app.Handler(h)
		}
		assembly.Modules = append(assembly.Modules, app.Module{Manifest: unit.Definition, Service: unit.Service, Handlers: handlers, AuditTarget: unit.AuditTarget})
	}
	for _, issuer := range []string{"partner_one", "partner_two"} {
		b, err := os.ReadFile("/run/secrets/" + issuer)
		if err != nil || len(b) < 32 {
			return app.Assembly{}, errors.New("missing provider fixture")
		}
		p := provider{issuer: issuer, digest: sha256.Sum256([]byte(strings.TrimSpace(string(b))))}
		if issuer == "partner_one" {
			alias, e := os.ReadFile("/run/secrets/partner_twin")
			if e != nil || len(alias) < 32 {
				return app.Assembly{}, errors.New("missing twin")
			}
			p.alias = sha256.Sum256([]byte(strings.TrimSpace(string(alias))))
		}
		assembly.Providers = append(assembly.Providers, p)
	}
	return assembly, nil
}
func main() {
	if os.Getenv("STONE_ENV") != "verify" {
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd := "serve"
	if len(os.Args) == 2 {
		cmd = os.Args[1]
	}
	assembly, err := assemble()
	if err == nil && cmd == "check-delivery" {
		err = testDelivery(ctx, assembly)
	} else if err == nil {
		err = app.RunWith(ctx, cmd, assembly)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fixture command failed", err)
		os.Exit(1)
	}
}

type provider struct {
	issuer        string
	digest, alias [32]byte
}

const twin = "00000000-0000-4000-8000-000000000001"
const principal = "shared/alpha+%"

func (p provider) Issuer() string { return p.issuer }
func (p provider) Verify(_ context.Context, credential string) (in.Subject, int64, error) {
	digest := sha256.Sum256([]byte(credential))
	if p.issuer == "partner_one" && subtle.ConstantTimeCompare(p.alias[:], digest[:]) == 1 {
		return in.Subject{Kind: in.ApplicationKind, Issuer: p.issuer, ID: twin}, 1, nil
	}
	if subtle.ConstantTimeCompare(p.digest[:], digest[:]) != 1 {
		return in.Subject{}, 0, &in.Error{Reason: "SESSION_INVALID"}
	}
	return in.Subject{Kind: in.ApplicationKind, Issuer: p.issuer, ID: principal}, 1, nil
}
func (p provider) Lookup(ctx context.Context, view in.View, id string) (in.SubjectSummary, error) {
	if id != principal && (id != twin || p.issuer != "partner_one") {
		return in.SubjectSummary{}, nil
	}
	s := in.SubjectSummary{Subject: in.Subject{Kind: in.ApplicationKind, Issuer: p.issuer, ID: id}, Label: p.issuer}
	err := support.Tx(view).QueryRowContext(ctx, "SELECT enabled,version FROM fixture_apps.identities WHERE issuer=$1 AND id=$2", p.issuer, id).Scan(&s.Available, &s.AuthVersion)
	return s, err
}
func (p provider) Search(ctx context.Context, v in.View, key string, page, size int32) ([]in.SubjectSummary, int64, error) {
	ids := []string{principal}
	if p.issuer == "partner_one" {
		ids = append(ids, twin)
	}
	var items []in.SubjectSummary
	for _, id := range ids {
		if !strings.Contains(p.issuer+id, key) {
			continue
		}
		s, err := p.Lookup(ctx, v, id)
		if err != nil {
			return nil, 0, err
		}
		s.Label += " · " + id
		items = append(items, s)
	}
	n := int64(len(items))
	return items[min(n, int64(page-1)*int64(size)):min(n, int64(page)*int64(size))], n, nil
}
