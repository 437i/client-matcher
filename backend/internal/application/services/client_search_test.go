package services

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
)

type searchCRM struct {
	searchErr error
	clients   []client.CRMClient
}

func (f searchCRM) Search(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error) {
	return f.clients, f.searchErr
}
func (searchCRM) GetByID(context.Context, string) (client.CRMClient, error) {
	panic("unexpected GetByID")
}

type searchSite struct {
	record client.SiteClient
	err    error
}

type candidateRecallCRM []client.CRMClient

func (records candidateRecallCRM) Search(_ context.Context, query string, options ports.CRMSearchOptions) ([]client.CRMClient, error) {
	queryTokens := client.TokenizeSearchQuery(query)
	var candidates []client.CRMClient
	for _, record := range records {
		if len(candidates) == options.Limit {
			break
		}
		if client.MatchCRMNameTokens(queryTokens, client.CRMNameSearchRepresentations(record)) > 0 {
			candidates = append(candidates, record)
		}
	}
	return candidates, nil
}

func (candidateRecallCRM) GetByID(context.Context, string) (client.CRMClient, error) {
	panic("unexpected GetByID")
}

func TestSearchSiteCandidatesIncludesRecallMatches(t *testing.T) {
	crm := candidateRecallCRM{
		{ID: "1", LastName: "Петров", FirstName: "Иван"},
		{ID: "2", SourceFullName: "Волков Александр Николаевич"},
	}
	for _, tc := range []struct{ name, fullName, wantID string }{
		{"missing CRM patronymic", "Иван Петров Сидорович", "1"},
		{"alias with blank CRM first name", "Саша Волков", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site := searchSite{record: client.SiteClient{FullName: tc.fullName}}
			result, err := NewClientSearchService(crm, site).SearchSiteCandidates(context.Background(), 73)
			if err != nil {
				t.Fatal(err)
			}
			if result.SearchStatus != SiteCandidateSearchCompleted || len(result.Candidates) != 1 || result.Candidates[0].ID != tc.wantID {
				t.Fatalf("status = %s, candidates = %+v, want completed with CRM ID %s", result.SearchStatus, result.Candidates, tc.wantID)
			}
		})
	}
}

func (f searchSite) GetByID(context.Context, int64) (client.SiteClient, error) {
	return f.record, f.err
}

func TestClientSearchPropagatesSourceErrors(t *testing.T) {
	cause := &wrappedSourceCause{label: "synthetic source cause"}
	for _, tc := range []struct {
		name      string
		err       error
		want      error
		forbidden error
	}{
		{"site unavailable", errors.Join(ports.ErrSiteSourceUnavailable, cause), ports.ErrSiteSourceUnavailable, client.ErrSiteNotFound},
		{"site missing", client.ErrSiteNotFound, client.ErrSiteNotFound, ports.ErrSiteSourceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewClientSearchService(searchCRM{}, searchSite{err: tc.err})
			_, err := s.GetSiteClient(context.Background(), 1)
			if !errors.Is(err, tc.want) || errors.Is(err, tc.forbidden) {
				t.Fatalf("error %v: want %v and not %v", err, tc.want, tc.forbidden)
			}
			if tc.name == "site unavailable" && !errors.Is(err, cause) {
				t.Fatalf("cause was lost: %v", err)
			}
			if tc.name == "site unavailable" {
				var gotCause *wrappedSourceCause
				if !errors.As(err, &gotCause) || gotCause != cause {
					t.Fatalf("errors.As did not preserve source cause: %#v", gotCause)
				}
			}
		})
	}
}

func TestClientSearchPropagatesCRMErrors(t *testing.T) {
	cause := &wrappedSourceCause{label: "synthetic CRM cause"}
	for _, tc := range []struct {
		name      string
		err       error
		want      error
		forbidden error
	}{
		{"technical failure", errors.Join(ports.ErrCRMSourceUnavailable, cause), ports.ErrCRMSourceUnavailable, client.ErrCRMNotFound},
		{"invalid response", errors.Join(ports.ErrCRMSourceInvalidResponse, cause), ports.ErrCRMSourceInvalidResponse, ports.ErrCRMSourceUnavailable},
		{"search budget", errors.Join(ports.ErrCRMSearchFailed, cause), ports.ErrCRMSearchFailed, ports.ErrCRMSourceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewClientSearchService(searchCRM{searchErr: tc.err}, searchSite{})
			_, err := s.SearchClients(context.Background(), "Иванов")
			if !errors.Is(err, tc.want) || errors.Is(err, tc.forbidden) || !errors.Is(err, cause) {
				t.Fatalf("error %v: want category %v, cause, and not %v", err, tc.want, tc.forbidden)
			}
			var gotCause *wrappedSourceCause
			if !errors.As(err, &gotCause) || gotCause != cause {
				t.Fatalf("errors.As did not preserve source cause: %#v", gotCause)
			}
		})
	}
}

func TestClientSearchIncomingContextTakesPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"deadline", context.DeadlineExceeded},
		{"cancellation", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			var cancel context.CancelFunc
			if tc.name == "deadline" {
				ctx, cancel = context.WithDeadline(ctx, time.Unix(1, 0))
			} else {
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			defer cancel()
			s := NewClientSearchService(searchCRM{searchErr: ports.ErrCRMSourceUnavailable}, searchSite{})
			_, err := s.SearchClients(ctx, "Иванов")
			if !errors.Is(err, tc.want) || errors.Is(err, ports.ErrCRMSourceUnavailable) {
				t.Fatalf("error %v: want incoming context %v only", err, tc.want)
			}
		})
	}
}

func TestClientSearchInternalCRMTimeoutRemainsSourceUnavailable(t *testing.T) {
	ctx := context.Background()
	err := errors.Join(ports.ErrCRMSourceUnavailable, context.DeadlineExceeded)
	s := NewClientSearchService(searchCRM{searchErr: err}, searchSite{})
	_, got := s.SearchClients(ctx, "Иванов")
	if !errors.Is(got, ports.ErrCRMSourceUnavailable) || !errors.Is(got, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("error %v, context error %v", got, ctx.Err())
	}
}

type orderedSearchCRM struct {
	order   *[]string
	query   string
	options ports.CRMSearchOptions
	clients []client.CRMClient
	err     error
}

func (f *orderedSearchCRM) Search(_ context.Context, query string, options ports.CRMSearchOptions) ([]client.CRMClient, error) {
	*f.order = append(*f.order, "crm")
	f.query, f.options = query, options
	return f.clients, f.err
}
func (*orderedSearchCRM) GetByID(context.Context, string) (client.CRMClient, error) {
	panic("unexpected GetByID")
}

type orderedSearchSite struct {
	order  *[]string
	record client.SiteClient
	err    error
	after  func()
	id     int64
}

func (f *orderedSearchSite) GetByID(_ context.Context, id int64) (client.SiteClient, error) {
	*f.order = append(*f.order, "site")
	f.id = id
	if f.after != nil {
		f.after()
	}
	return f.record, f.err
}

func TestSearchSiteCandidatesUsesOriginalFullNameAfterSITE(t *testing.T) {
	for _, name := range []string{"  Иванов   Иван Петрович  ", "Иванов Иван Петрович Сергеевич"} {
		t.Run(name, func(t *testing.T) {
			order := []string{}
			birth := &client.Date{Year: 2010, Month: 1, Day: 2}
			site := client.SiteClient{ID: 73, FullName: name, Birthday: birth}
			candidate := client.CRMClient{ID: "9001", SourceFullName: "Иванов Иван Петрович", Birthday: &client.Date{Year: 2011, Month: 2, Day: 3}}
			crm := &orderedSearchCRM{order: &order, clients: []client.CRMClient{candidate}}
			sitePort := &orderedSearchSite{order: &order, record: site}
			result, err := NewClientSearchService(crm, sitePort).SearchSiteCandidates(context.Background(), 73)
			if err != nil {
				t.Fatal(err)
			}
			if sitePort.id != 73 || crm.query != name || crm.options != (ports.CRMSearchOptions{Limit: 200, Birthday: birth, Origin: "site_first"}) {
				t.Fatalf("site ID/query/options = %d/%q/%+v", sitePort.id, crm.query, crm.options)
			}
			if len(order) != 2 || order[0] != "site" || order[1] != "crm" {
				t.Fatalf("call order = %v", order)
			}
			if result.SiteClient != site || result.SearchStatus != SiteCandidateSearchCompleted || result.SearchReason != "" || len(result.Candidates) != 1 || result.Candidates[0].ID != candidate.ID {
				t.Fatalf("unexpected result: %+v", result)
			}
		})
	}
}

func TestSearchSiteCandidatesSkipsCRMWithoutSearchTokens(t *testing.T) {
	for _, name := range []string{"", "   \t\n", "— …"} {
		t.Run(name, func(t *testing.T) {
			order := []string{}
			site := client.SiteClient{ID: 8, FullName: name}
			crm := &orderedSearchCRM{order: &order}
			result, err := NewClientSearchService(crm, &orderedSearchSite{order: &order, record: site}).SearchSiteCandidates(context.Background(), 8)
			if err != nil || result == nil {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if result.SiteClient != site || result.SearchStatus != SiteCandidateSearchNotPerformed || result.SearchReason != SiteCandidateSearchNoName || result.Candidates == nil || len(result.Candidates) != 0 {
				t.Fatalf("unexpected result: %+v", result)
			}
			if len(order) != 1 || order[0] != "site" {
				t.Fatalf("call order = %v", order)
			}
		})
	}
}

func TestSearchSiteCandidatesPartialAndShortName(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fullName   string
		crmErr     error
		wantStatus SiteCandidateSearchStatus
		wantReason string
		wantCalls  int
	}{
		{"partial", "Иванов Иван", errors.Join(ports.ErrCRMSearchFailed, ports.ErrCRMSearchIncomplete), SiteCandidateSearchPartial, SiteCandidateSearchPageBudget, 1},
		{"one rune", " И ", nil, SiteCandidateSearchNotPerformed, SiteCandidateSearchTooShort, 0},
		{"two runes", "Ив", nil, SiteCandidateSearchCompleted, "", 1},
		{"one rune multibyte", " А ", nil, SiteCandidateSearchNotPerformed, SiteCandidateSearchTooShort, 0},
		{"two tokens", "А Б", nil, SiteCandidateSearchCompleted, "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			order := []string{}
			crm := &orderedSearchCRM{order: &order, clients: []client.CRMClient{{ID: "1"}}, err: tc.crmErr}
			site := &orderedSearchSite{order: &order, record: client.SiteClient{ID: 2, FullName: tc.fullName}}
			got, err := NewClientSearchService(crm, site).SearchSiteCandidates(context.Background(), 2)
			if err != nil || got.SearchStatus != tc.wantStatus || got.SearchReason != tc.wantReason || len(order) != 1+tc.wantCalls {
				t.Fatalf("result=%+v order=%v err=%v", got, order, err)
			}
		})
	}
}

func TestSearchSiteCandidatesBirthdayTiebreak(t *testing.T) {
	const fullName = "  Иванов Иван Петрович  "
	exact := &client.Date{Year: 2012, Month: 2, Day: 29}
	invalid := &client.Date{Year: 2011, Month: 2, Day: 29}
	other := &client.Date{Year: 2012, Month: 2, Day: 28}
	dates := []*client.Date{other, exact, nil, exact, invalid}
	var input, matches, nonMatches []client.CRMClient
	for i := range 24 {
		date := dates[i%len(dates)]
		candidate := client.CRMClient{ID: strconv.Itoa(i + 1), SourceFullName: "Иванов Иван Петрович", Birthday: date}
		input = append(input, candidate)
		if date == exact {
			matches = append(matches, candidate)
		} else {
			nonMatches = append(nonMatches, candidate)
		}
	}
	lower := client.CRMClient{ID: "25", SourceFullName: "Иванов Иван", Birthday: exact}
	query := client.TokenizeSearchQuery(fullName)
	score := func(candidate client.CRMClient) int {
		return client.MatchNameTokens(query, client.TokenizeCRMName(candidate))
	}
	if score(lower) <= 0 || score(lower) >= score(input[0]) {
		t.Fatalf("fixture must have a positive lower name score, got %d vs %d", score(lower), score(input[0]))
	}
	input = append([]client.CRMClient{lower}, input...)
	slices.SortStableFunc(input, func(a, b client.CRMClient) int { return cmp.Compare(score(b), score(a)) })
	wantSorted := append(matches, nonMatches...)
	wantSorted = append(wantSorted, lower)
	siteExact := *exact
	siteInvalid := *invalid
	for _, tc := range []struct {
		name       string
		siteDate   *client.Date
		crmErr     error
		wantStatus SiteCandidateSearchStatus
		wantReason string
		want       []client.CRMClient
	}{
		{"completed", &siteExact, nil, SiteCandidateSearchCompleted, "", wantSorted},
		{"partial", &siteExact, ports.ErrCRMSearchIncomplete, SiteCandidateSearchPartial, SiteCandidateSearchPageBudget, wantSorted},
		{"read failed", &siteExact, errors.Join(ports.ErrCRMSearchIncomplete, ports.ErrCRMSearchReadFailed, ports.ErrCRMSourceUnavailable), SiteCandidateSearchPartial, SiteCandidateSearchReadFailed, wantSorted},
		{"missing SITE date", nil, nil, SiteCandidateSearchCompleted, "", input},
		{"invalid SITE date", &siteInvalid, nil, SiteCandidateSearchCompleted, "", input},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidates := slices.Clone(input)
			site := searchSite{record: client.SiteClient{FullName: fullName, Birthday: tc.siteDate}}
			crm := searchCRM{clients: candidates, searchErr: tc.crmErr}
			result, err := NewClientSearchService(crm, site).SearchSiteCandidates(context.Background(), 73)
			if err != nil {
				t.Fatal(err)
			}
			if result.SearchStatus != tc.wantStatus || result.SearchReason != tc.wantReason {
				t.Fatalf("status/reason = %s/%q, want %s/%q", result.SearchStatus, result.SearchReason, tc.wantStatus, tc.wantReason)
			}
			if !slices.Equal(candidates, input) {
				t.Fatal("CRM result slice was mutated")
			}
			if len(result.Candidates) != len(tc.want) {
				t.Fatalf("got %d candidates, want %d", len(result.Candidates), len(tc.want))
			}
			for i, want := range tc.want {
				if got := result.Candidates[i]; got != want {
					t.Fatalf("candidate %d = %+v, want %+v", i, got, want)
				}
			}
		})
	}
}

func TestSearchSiteCandidatesBirthdayBeforeLimit(t *testing.T) {
	const name = "Иванов Иван Петрович"
	birth := &client.Date{Year: 2012, Month: 2, Day: 29}
	input := make([]client.CRMClient, 60)
	for i := range input {
		input[i] = client.CRMClient{ID: strconv.Itoa(i + 1), SourceFullName: name}
	}
	input[58].Birthday = birth
	input[59].SourceFullName = "Иванов Иван"
	input[59].Birthday = birth
	original := slices.Clone(input)
	var order []string
	crm := &orderedSearchCRM{order: &order, clients: input}
	s := NewClientSearchService(crm, searchSite{record: client.SiteClient{FullName: name, Birthday: birth}})
	got, err := s.SearchSiteCandidates(t.Context(), 73)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]client.CRMClient{original[58]}, original[:49]...)
	if len(got.Candidates) != 50 || !slices.Equal(got.Candidates, want) || !slices.Equal(input, original) {
		t.Fatalf("unexpected visible candidates or mutated CRM results: %v", got.Candidates)
	}
	if _, err := s.SearchClients(t.Context(), name); err != nil || crm.options != (ports.CRMSearchOptions{Limit: 50, Origin: "legacy_get"}) {
		t.Fatalf("manual search limit = %d, err = %v", crm.options.Limit, err)
	}
}

func TestSearchSiteCandidatesLowerNameScoreCanFallOutsideVisibleWindow(t *testing.T) {
	const query = "Миша Петров"
	birth := &client.Date{Year: 2012, Month: 2, Day: 29}
	target := client.CRMClient{ID: "100", LastName: "Петроов", FirstName: "Михаил", Birthday: birth}
	candidates := []client.CRMClient{target}
	for i := range 51 {
		candidates = append(candidates, client.CRMClient{ID: strconv.Itoa(i + 1), LastName: "Петров", FirstName: "Михаилов"})
	}
	var order []string
	crm := &orderedSearchCRM{order: &order, clients: candidates}
	svc := NewClientSearchService(crm, searchSite{record: client.SiteClient{ID: 73, FullName: query, Birthday: birth}})
	got, err := svc.SearchSiteCandidates(t.Context(), 73)
	if err != nil || got.SearchStatus != SiteCandidateSearchCompleted || crm.options.Limit != 200 || len(got.Candidates) != 50 {
		t.Fatalf("search = %+v, %v, limit = %d", got, err, crm.options.Limit)
	}
	for _, candidate := range got.Candidates {
		if candidate.ID == target.ID {
			t.Fatal("birthday match displaced a candidate with a higher name score")
		}
	}
}

func TestSearchSiteCandidatesPropagatesErrorsWithoutPartialResult(t *testing.T) {
	cause := &wrappedSourceCause{label: "site cause"}
	for _, tc := range []struct {
		name      string
		siteErr   error
		crmErr    error
		want      error
		forbidden error
	}{
		{"site not found", client.ErrSiteNotFound, nil, client.ErrSiteNotFound, ports.ErrSiteSourceUnavailable},
		{"site unavailable", errors.Join(ports.ErrSiteSourceUnavailable, cause), nil, ports.ErrSiteSourceUnavailable, client.ErrSiteNotFound},
		{"crm unavailable", nil, errors.Join(ports.ErrCRMSourceUnavailable, cause), ports.ErrCRMSourceUnavailable, client.ErrCRMNotFound},
		{"crm invalid response", nil, errors.Join(ports.ErrCRMSourceInvalidResponse, cause), ports.ErrCRMSourceInvalidResponse, ports.ErrCRMSourceUnavailable},
		{"crm search failed", nil, errors.Join(ports.ErrCRMSearchFailed, cause), ports.ErrCRMSearchFailed, ports.ErrCRMSourceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			order := []string{}
			crm := &orderedSearchCRM{order: &order, err: tc.crmErr, clients: []client.CRMClient{{ID: "partial"}}}
			site := &orderedSearchSite{order: &order, record: client.SiteClient{FullName: "Иван Иванов"}, err: tc.siteErr}
			result, err := NewClientSearchService(crm, site).SearchSiteCandidates(context.Background(), 4)
			if result != nil || !errors.Is(err, tc.want) || errors.Is(err, tc.forbidden) {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if tc.name == "site unavailable" && !errors.Is(err, cause) {
				t.Fatalf("site cause lost: %v", err)
			}
			if tc.crmErr != nil {
				if !errors.Is(err, cause) {
					t.Fatalf("CRM cause lost: %v", err)
				}
				var gotCause *wrappedSourceCause
				if !errors.As(err, &gotCause) || gotCause != cause {
					t.Fatalf("CRM errors.As did not preserve cause: %#v", gotCause)
				}
			}
			if tc.siteErr != nil {
				if len(order) != 1 || order[0] != "site" {
					t.Fatalf("call order = %v", order)
				}
			} else if len(order) != 2 || order[0] != "site" || order[1] != "crm" {
				t.Fatalf("call order = %v", order)
			}
		})
	}
}

func TestSearchSiteCandidatesContextPrecedenceAndCancellationBetweenPorts(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"incoming deadline", context.DeadlineExceeded},
		{"incoming cancellation", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			if tc.want == context.DeadlineExceeded {
				cancel()
				ctx, cancel = context.WithDeadline(context.Background(), time.Unix(1, 0))
			}
			defer cancel()
			order := []string{}
			crm := &orderedSearchCRM{order: &order, err: ports.ErrCRMSourceUnavailable}
			site := &orderedSearchSite{order: &order, record: client.SiteClient{FullName: "Иван Иванов"}, err: tc.want}
			result, err := NewClientSearchService(crm, site).SearchSiteCandidates(ctx, 4)
			if result != nil || !errors.Is(err, tc.want) || errors.Is(err, ports.ErrCRMSourceUnavailable) {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	order := []string{}
	crm := &orderedSearchCRM{order: &order}
	site := &orderedSearchSite{order: &order, record: client.SiteClient{FullName: "Иван Иванов"}, after: cancel}
	result, err := NewClientSearchService(crm, site).SearchSiteCandidates(ctx, 4)
	if result != nil || !errors.Is(err, context.Canceled) || len(order) != 1 || order[0] != "site" {
		t.Fatalf("result=%+v err=%v call order=%v", result, err, order)
	}
}

func TestSearchSiteCandidatesInternalCRMTimeoutAndEmptyResults(t *testing.T) {
	t.Run("internal timeout remains CRM category", func(t *testing.T) {
		order := []string{}
		crmErr := errors.Join(ports.ErrCRMSourceUnavailable, context.DeadlineExceeded)
		result, err := NewClientSearchService(&orderedSearchCRM{order: &order, err: crmErr}, &orderedSearchSite{order: &order, record: client.SiteClient{FullName: "Иван Иванов"}}).SearchSiteCandidates(context.Background(), 3)
		if result != nil || !errors.Is(err, ports.ErrCRMSourceUnavailable) || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	})
	t.Run("empty successful search", func(t *testing.T) {
		order := []string{}
		result, err := NewClientSearchService(&orderedSearchCRM{order: &order}, &orderedSearchSite{order: &order, record: client.SiteClient{FullName: "Иван Иванов"}}).SearchSiteCandidates(context.Background(), 3)
		if err != nil || result == nil || result.SearchStatus != SiteCandidateSearchCompleted || result.Candidates == nil || len(result.Candidates) != 0 || len(order) != 2 || order[0] != "site" || order[1] != "crm" {
			t.Fatalf("result=%+v err=%v call order=%v", result, err, order)
		}
	})
}

type manualGetCRM struct {
	get func(context.Context, string) (client.CRMClient, error)
}

func (f manualGetCRM) Search(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error) {
	panic("unexpected Search")
}
func (f manualGetCRM) GetByID(ctx context.Context, id string) (client.CRMClient, error) {
	return f.get(ctx, id)
}

func TestGetCRMClientPreservesContextAndResult(t *testing.T) {
	ctx := context.WithValue(context.Background(), struct{}{}, "marker")
	want := client.CRMClient{ID: "1352", SourceFullName: "Иванов Иван"}
	crm := manualGetCRM{get: func(got context.Context, id string) (client.CRMClient, error) {
		if got != ctx || id != want.ID {
			t.Fatal("context or ID lost")
		}
		return want, nil
	}}
	got, err := NewClientSearchService(crm, searchSite{}).GetCRMClient(ctx, want.ID)
	if err != nil || got != want {
		t.Fatalf("result=%+v err=%v", got, err)
	}
}

func TestGetCRMClientPropagatesErrors(t *testing.T) {
	cause := &wrappedSourceCause{label: "synthetic CRM cause"}
	for _, category := range []error{client.ErrCRMNotFound, ports.ErrCRMSourceUnavailable, ports.ErrCRMSourceInvalidResponse, ports.ErrCRMSearchFailed} {
		t.Run(category.Error(), func(t *testing.T) {
			sourceErr := errors.Join(category, cause)
			crm := manualGetCRM{get: func(context.Context, string) (client.CRMClient, error) { return client.CRMClient{}, sourceErr }}
			_, err := NewClientSearchService(crm, searchSite{}).GetCRMClient(context.Background(), "1")
			var gotCause *wrappedSourceCause
			if !errors.Is(err, category) || !errors.Is(err, cause) || !errors.As(err, &gotCause) || gotCause != cause {
				t.Fatalf("lost error: %v", err)
			}
		})
	}
}

func TestGetCRMClientChecksContextAfterPort(t *testing.T) {
	for _, portErr := range []error{nil, ports.ErrCRMSourceUnavailable} {
		ctx, cancel := context.WithCancel(context.Background())
		crm := manualGetCRM{get: func(got context.Context, _ string) (client.CRMClient, error) {
			if got != ctx {
				t.Fatal("context lost")
			}
			cancel()
			return client.CRMClient{ID: "1"}, portErr
		}}
		got, err := NewClientSearchService(crm, searchSite{}).GetCRMClient(ctx, "1")
		if got != (client.CRMClient{}) || !errors.Is(err, context.Canceled) {
			t.Fatalf("result=%+v err=%v", got, err)
		}
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer cancel()
	crm := manualGetCRM{get: func(context.Context, string) (client.CRMClient, error) {
		return client.CRMClient{ID: "1"}, ports.ErrCRMSourceUnavailable
	}}
	got, err := NewClientSearchService(crm, searchSite{}).GetCRMClient(ctx, "1")
	if got != (client.CRMClient{}) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("result=%+v err=%v", got, err)
	}
}

func TestGetCRMClientInternalTimeoutRemainsSourceError(t *testing.T) {
	crm := manualGetCRM{get: func(context.Context, string) (client.CRMClient, error) {
		return client.CRMClient{}, errors.Join(ports.ErrCRMSourceUnavailable, context.DeadlineExceeded)
	}}
	_, err := NewClientSearchService(crm, searchSite{}).GetCRMClient(context.Background(), "1")
	if !errors.Is(err, ports.ErrCRMSourceUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error=%v", err)
	}
}

type manualSearchReader struct {
	searchCRM
	search func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error)
}

func (r manualSearchReader) Search(ctx context.Context, query string, options ports.CRMSearchOptions) ([]client.CRMClient, error) {
	return r.search(ctx, query, options)
}

func TestSearchManualClients(t *testing.T) {
	cards := []client.CRMClient{{ID: "2"}, {ID: "1"}}
	incomplete := errors.Join(ports.ErrCRMSearchFailed, ports.ErrCRMSearchIncomplete)
	for _, tc := range []struct {
		name               string
		cards              []client.CRMClient
		sourceErr, wantErr error
		status, reason     string
	}{
		{"completed", cards, nil, nil, "completed", ""},
		{"completed empty", nil, nil, nil, "completed", ""},
		{"joined incomplete", cards, incomplete, nil, "partial", "page_budget_exceeded"},
		{"incomplete empty", nil, ports.ErrCRMSearchIncomplete, nil, "partial", "page_budget_exceeded"},
		{"read failed", cards, errors.Join(ports.ErrCRMSearchIncomplete, ports.ErrCRMSearchReadFailed, client.ErrInvalidSourceData), nil, "partial", "read_failed"},
		{"read failed empty", nil, errors.Join(ports.ErrCRMSearchIncomplete, ports.ErrCRMSearchReadFailed, ports.ErrCRMSourceUnavailable), nil, "partial", "read_failed"},
		{"search failed", cards, ports.ErrCRMSearchFailed, ports.ErrCRMSearchFailed, "", ""},
		{"invalid response", cards, ports.ErrCRMSourceInvalidResponse, ports.ErrCRMSourceInvalidResponse, "", ""},
		{"unavailable", cards, ports.ErrCRMSourceUnavailable, ports.ErrCRMSourceUnavailable, "", ""},
		{"canceled", cards, incomplete, context.Canceled, "", ""},
		{"deadline", cards, incomplete, context.DeadlineExceeded, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.wantErr == context.DeadlineExceeded {
				var cancelDeadline context.CancelFunc
				ctx, cancelDeadline = context.WithDeadline(ctx, time.Unix(1, 0))
				defer cancelDeadline()
			}
			calls := 0
			reader := manualSearchReader{search: func(gotCtx context.Context, query string, options ports.CRMSearchOptions) ([]client.CRMClient, error) {
				calls++
				if gotCtx != ctx || query != "Иван" || options != (ports.CRMSearchOptions{Limit: 50, Origin: "manual_name"}) {
					t.Fatalf("unexpected CRM call: context=%v query=%q options=%+v", gotCtx, query, options)
				}
				if tc.wantErr == context.Canceled {
					cancel()
				}
				return tc.cards, tc.sourceErr
			}}
			svc := NewClientSearchService(reader, nil)
			if result, err := svc.SearchManualClients(ctx, "  "); result != nil || !errors.Is(err, ErrQueryEmpty) || calls != 0 {
				t.Fatalf("empty query: result=%+v err=%v calls=%d", result, err, calls)
			}
			result, err := svc.SearchManualClients(ctx, "  Иван  ")
			if !errors.Is(err, tc.wantErr) || calls != 1 {
				t.Fatalf("err=%v want=%v calls=%d", err, tc.wantErr, calls)
			}
			if tc.wantErr != nil {
				if result != nil {
					t.Fatalf("error returned candidates: %+v", result)
				}
				return
			}
			if result == nil || result.Candidates == nil || !slices.Equal(result.Candidates, tc.cards) || string(result.SearchStatus) != tc.status || result.SearchReason != tc.reason {
				t.Fatalf("unexpected result: %+v", result)
			}
		})
	}
}

func TestSearchSiteCandidatesRanksConflictingTitleByUF(t *testing.T) {
	birth := &client.Date{Year: 2010, Month: 1, Day: 2}
	crm := searchCRM{clients: []client.CRMClient{
		{ID: "1", SourceFullName: "Петров Пётр"},
		{ID: "2", SourceFullName: "Иванов Иван", LastName: "Петров", FirstName: "Пётр", Birthday: birth},
	}}
	site := searchSite{record: client.SiteClient{ID: 73, FullName: "Петров Пётр", Birthday: birth}}
	got, err := NewClientSearchService(crm, site).SearchSiteCandidates(t.Context(), 73)
	if err != nil || len(got.Candidates) != 2 || got.Candidates[0].ID != "2" || got.Candidates[1].ID != "1" {
		t.Fatalf("search = %+v, %v, want equal name scores and matching birthday first", got, err)
	}
}
