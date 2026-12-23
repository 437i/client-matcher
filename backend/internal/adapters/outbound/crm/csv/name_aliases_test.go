package csv

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/adapters/outbound"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	"github.com/google/uuid"
)

type aliasSite struct{ record client.SiteClient }

func (s aliasSite) GetByID(context.Context, int64) (client.SiteClient, error) { return s.record, nil }

type aliasClock struct{}

func (aliasClock) Now() time.Time { return time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC) }

type aliasLinks struct{ decisions []link.Decision }

func (*aliasLinks) LookupBySourceIDs(context.Context, string, int64) (bool, bool, error) {
	return false, false, nil
}
func (*aliasLinks) Create(context.Context, link.Decision) (link.ClientLink, error) {
	panic("unexpected legacy create")
}
func (r *aliasLinks) SaveLink(_ context.Context, w ports.LinkWrite) (link.ClientLink, error) {
	r.decisions = append(r.decisions, w.Decision)
	return link.ClientLink{CRMID: w.Decision.CRMID, SiteID: w.Decision.SiteID}, nil
}
func (*aliasLinks) WasPairRevoked(context.Context, int64, string) (bool, error) {
	return false, nil
}
func (*aliasLinks) List(context.Context) ([]link.ClientLink, error) { return nil, nil }

func TestExpandedAliasesSiteFirstAndSave(t *testing.T) {
	var rows strings.Builder
	rows.WriteString("id,title,birthday,clinic\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&rows, "other%d,Петров Борис,2001-01-01,A\n", i)
	}
	rows.WriteString("a,Петров Михаил,2001-01-02,A\nz,Петров Михаил,2001-01-01,A\nn,Петров Михаил,,A\n")
	base := newRepo(t, rows.String())
	for _, title := range []bool{false, true} {
		t.Run(fmt.Sprint("title=", title), func(t *testing.T) {
			repo := base
			if title {
				repo = newRepo(t, rows.String())
				for i := range repo.records {
					c := repo.records[i].client
					c.SourceFullName = c.FullName()
					repo.records[i].client = c
					repo.records[i].representations = client.CRMNameSearchRepresentations(c)
					repo.byID[c.ID] = c
				}
			}
			for _, birthday := range []string{"2001-01-01", ""} {
				t.Run("birthday="+birthday, func(t *testing.T) {
					date, err := client.ParseOptionalDate(birthday)
					if err != nil {
						t.Fatal(err)
					}
					site := aliasSite{client.SiteClient{ID: 1, FullName: "Миша Петров", ShortName: "Миша", LastName: "Петров", Birthday: date}}
					raw, err := repo.Search(t.Context(), "Миша Петров", ports.CRMSearchOptions{Limit: 200})
					if err != nil || !slices.Equal(ids(raw), []string{"a", "n", "z"}) {
						t.Fatalf("Search = %v, %v", ids(raw), err)
					}
					result, err := services.NewClientSearchService(repo, site).SearchSiteCandidates(t.Context(), 1)
					want := []string{"z", "a", "n"}
					if birthday == "" {
						want = []string{"a", "n", "z"}
					}
					if err != nil || !slices.Equal(ids(result.Candidates), want) {
						t.Fatalf("SITE-first = %+v, %v", result, err)
					}
					for _, c := range result.Candidates {
						before := matcher.Assess(c, site.record)
						links := &aliasLinks{}
						clock := aliasClock{}
						svc := services.NewClientLinkService(repo, site, links, outbound.NewHMACToken([32]byte{1}, clock), clock)
						assessed, err := svc.Assess(t.Context(), c.ID, 1, nil)
						if err != nil || !reflect.DeepEqual(assessed.Assessment, before) || assessed.Status != matcher.StatusRequiresConfirmation || assessed.Token == nil {
							t.Fatalf("Assess = %+v, %v", assessed, err)
						}
						if birthday == "" || c.Birthday == nil {
							if !slices.Contains(assessed.ConfirmationCodes(), "birthday:missing") {
								t.Fatal("missing birthday lost")
							}
						}
						if _, err := svc.CreateLink(t.Context(), c.ID, 1, assessed.Token, false, ""); !errors.Is(err, services.ErrConfirmationRequired) || len(links.decisions) != 0 {
							t.Fatalf("unconfirmed save = %v", err)
						}
						bad := *assessed.Token + "invalid"
						if _, err := svc.CreateLink(t.Context(), c.ID, 1, &bad, true, "Проверено"); err == nil || len(links.decisions) != 0 {
							t.Fatal("invalid token accepted")
						}
						if _, err := svc.CreateLink(t.Context(), c.ID, 1, assessed.Token, true, "Проверено"); err != nil || len(links.decisions) != 1 {
							t.Fatalf("confirmed save = %v", err)
						}
						audit := links.decisions[0].Confirmation
						if audit == nil || audit.Reason != "Проверено" || !audit.At.Equal(clock.Now()) || !slices.Equal(audit.Codes, before.ConfirmationCodes()) {
							t.Fatalf("audit = %+v", audit)
						}
					}
				})
			}
		})
	}
}

func (*aliasLinks) RevokeLink(context.Context, uuid.UUID, string, string) error {
	panic("unexpected revoke")
}
func (*aliasLinks) ReplaceLink(context.Context, uuid.UUID, ports.LinkWrite, string) (link.ClientLink, error) {
	panic("unexpected replace")
}

func (*aliasLinks) LinkByID(context.Context, uuid.UUID) (link.ClientLink, error) {
	panic("unexpected link lookup")
}
func (*aliasLinks) LookupExcluding(context.Context, uuid.UUID, string, int64) (bool, bool, error) {
	panic("unexpected excluding lookup")
}
