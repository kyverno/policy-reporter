package database

import (
	"context"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/openreports/reports-api/apis/openreports.io/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/kyverno/policy-reporter/pkg/openreports"
	"github.com/kyverno/policy-reporter/pkg/report/result"
)

func seedQueryParamsStore(t *testing.T) (*Store, func()) {
	t.Helper()

	ctx := context.Background()
	db, err := NewSQLiteDB(filepath.Join(t.TempDir(), "query_params.db"))
	if err != nil {
		t.Fatal(err)
	}

	store, err := NewStore(db, "test")
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := store.PrepareDatabase(ctx); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}

	type seedEntry struct {
		reportName string
		resName    string
		ns         string
		status     v1alpha1.Result
		severity   v1alpha1.ResultSeverity
		labels     map[string]string
		properties map[string]string
		created    int64
	}

	entries := []seedEntry{
		{
			reportName: "report-alpha",
			resName:    "res-pass",
			ns:         "ns-a",
			status:     "pass",
			severity:   "info",
			labels:     map[string]string{"app.kubernetes.io/name": "alpha"},
			properties: map[string]string{"owner-team": "core", "app.kubernetes.io/part-of": "auth"},
			created:    100,
		},
		{
			reportName: "report-beta",
			resName:    "res-warn",
			ns:         "ns-b",
			status:     "warn",
			severity:   "low",
			labels:     map[string]string{"app.kubernetes.io/name": "beta"},
			properties: map[string]string{"owner-team": "platform"},
			created:    200,
		},
		{
			reportName: "report-gamma",
			resName:    "res-fail",
			ns:         "ns-c",
			status:     "fail",
			severity:   "medium",
			labels:     map[string]string{"app.kubernetes.io/name": "gamma"},
			properties: map[string]string{"owner-team": "backend"},
			created:    300,
		},
		{
			reportName: "report-delta",
			resName:    "res-error",
			ns:         "ns-d",
			status:     "error",
			severity:   "high",
			labels:     map[string]string{"env": "prod"},
			properties: map[string]string{"owner-team": "sre"},
			created:    400,
		},
		{
			reportName: "report-epsilon",
			resName:    "res-skip",
			ns:         "ns-e",
			status:     "skip",
			severity:   "critical",
			labels:     map[string]string{"env": "staging"},
			created:    500,
		},
		{
			reportName: "report-zeta",
			resName:    "res-unknown",
			ns:         "ns-f",
			status:     "fail",
			severity:   "",
			labels:     map[string]string{"app.kubernetes.io/name": "zeta"},
			created:    600,
		},
	}

	recond := result.NewReconditioner(nil)
	for _, e := range entries {
		rep := &openreports.ReportAdapter{
			Report: &v1alpha1.Report{
				ObjectMeta: metav1.ObjectMeta{
					Name:      e.reportName,
					Namespace: e.ns,
					Labels:    e.labels,
				},
				Results: []v1alpha1.ReportResult{
					{
						Source:      "kyverno",
						Policy:      "policy-" + e.resName,
						Rule:        "rule-" + e.resName,
						Category:    "cat",
						Result:      e.status,
						Severity:    e.severity,
						Description: "msg-" + e.resName,
						Properties:  e.properties,
						Timestamp:   metav1.Timestamp{Seconds: e.created},
						Subjects: []corev1.ObjectReference{
							{
								APIVersion: "v1",
								Kind:       "Pod",
								Name:       e.resName,
								Namespace:  e.ns,
								UID:        types.UID("uid-" + e.resName),
							},
						},
					},
				},
			},
		}
		if err := store.Add(ctx, recond.Prepare(rep)); err != nil {
			_ = db.Close()
			t.Fatalf("seed %s: %v", e.reportName, err)
		}
	}

	allRows, err := store.FetchNamespaceResourceResults(ctx, Filter{}, Pagination{SortBy: []string{"resource_name"}, Direction: "ASC"})
	if err != nil {
		_ = db.Close()
		t.Fatalf("verify seed: %v", err)
	}
	if len(allRows) != len(entries) {
		_ = db.Close()
		t.Fatalf("seeded %d resource rows, want %d", len(allRows), len(entries))
	}

	return store, func() { _ = db.Close() }
}

func resourceNames(rows []ResourceResult) []string {
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = r.Resource.Name
	}
	return names
}

func sortedNames(rows []ResourceResult) []string {
	names := resourceNames(rows)
	sort.Strings(names)
	return names
}

var unusualInputs = []string{
	"1",
	"0",
	"pass) OR (1",
	"x'",
	`x"`,
	`x\`,
	"a?b",
	"(SELECT 1)",
}

func TestQueryParamsStatusAndSeverityFilters(t *testing.T) {
	ctx := context.Background()
	store, cleanup := seedQueryParamsStore(t)
	defer cleanup()

	allSorted := []string{"res-error", "res-fail", "res-pass", "res-skip", "res-unknown", "res-warn"}

	cases := []struct {
		name   string
		filter Filter
		want   []string
	}{
		{name: "status pass", filter: Filter{Status: []string{"pass"}}, want: []string{"res-pass"}},
		{name: "status warn", filter: Filter{Status: []string{"warn"}}, want: []string{"res-warn"}},
		{name: "status fail", filter: Filter{Status: []string{"fail"}}, want: []string{"res-fail", "res-unknown"}},
		{name: "status error", filter: Filter{Status: []string{"error"}}, want: []string{"res-error"}},
		{name: "status skip", filter: Filter{Status: []string{"skip"}}, want: []string{"res-skip"}},
		{name: "status multiple", filter: Filter{Status: []string{"warn", "skip"}}, want: []string{"res-skip", "res-warn"}},
		{name: "status uppercase", filter: Filter{Status: []string{"FAIL"}}, want: []string{"res-fail", "res-unknown"}},
		{name: "status unknown value", filter: Filter{Status: []string{"banana"}}, want: allSorted},
		{name: "status mixed unknown and valid", filter: Filter{Status: []string{"banana", "fail"}}, want: []string{"res-fail", "res-unknown"}},

		{name: "severity info", filter: Filter{Severities: []string{"info"}}, want: []string{"res-pass"}},
		{name: "severity low", filter: Filter{Severities: []string{"low"}}, want: []string{"res-warn"}},
		{name: "severity medium", filter: Filter{Severities: []string{"medium"}}, want: []string{"res-fail"}},
		{name: "severity high", filter: Filter{Severities: []string{"high"}}, want: []string{"res-error"}},
		{name: "severity critical", filter: Filter{Severities: []string{"critical"}}, want: []string{"res-skip"}},
		{name: "severity unknown column", filter: Filter{Severities: []string{"unknown"}}, want: []string{"res-unknown"}},
		{name: "severity multiple", filter: Filter{Severities: []string{"high", "critical"}}, want: []string{"res-error", "res-skip"}},
		{name: "severity uppercase", filter: Filter{Severities: []string{"HIGH"}}, want: []string{"res-error"}},
		{name: "severity unknown value", filter: Filter{Severities: []string{"banana"}}, want: allSorted},
		{name: "severity mixed unknown and valid", filter: Filter{Severities: []string{"banana", "high"}}, want: []string{"res-error"}},
	}

	for _, input := range unusualInputs {
		cases = append(cases,
			struct {
				name   string
				filter Filter
				want   []string
			}{name: "status unusual " + input, filter: Filter{Status: []string{input}}, want: allSorted},
			struct {
				name   string
				filter Filter
				want   []string
			}{name: "severity unusual " + input, filter: Filter{Severities: []string{input}}, want: allSorted},
		)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := store.FetchNamespaceResourceResults(ctx, tc.filter, Pagination{SortBy: []string{"resource_name"}, Direction: "ASC"})
			if err != nil {
				t.Fatalf("FetchNamespaceResourceResults error = %v", err)
			}
			got := sortedNames(rows)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got rows %v, want %v", got, tc.want)
			}

			count, err := store.CountNamespaceResourceResults(ctx, tc.filter)
			if err != nil {
				t.Fatalf("CountNamespaceResourceResults error = %v", err)
			}
			if count != len(tc.want) {
				t.Fatalf("got count %d, want %d", count, len(tc.want))
			}
		})
	}
}

func TestQueryParamsPaginationAndSort(t *testing.T) {
	ctx := context.Background()
	store, cleanup := seedQueryParamsStore(t)
	defer cleanup()

	allSorted := []string{"res-error", "res-fail", "res-pass", "res-skip", "res-unknown", "res-warn"}
	allDesc := []string{"res-warn", "res-unknown", "res-skip", "res-pass", "res-fail", "res-error"}

	t.Run("resource sortBy ASC and DESC", func(t *testing.T) {
		asc, err := store.FetchNamespaceResourceResults(ctx, Filter{}, Pagination{SortBy: []string{"resource_name"}, Direction: "ASC"})
		if err != nil {
			t.Fatal(err)
		}
		if got := resourceNames(asc); !reflect.DeepEqual(got, allSorted) {
			t.Fatalf("ASC order = %v, want %v", got, allSorted)
		}

		desc, err := store.FetchNamespaceResourceResults(ctx, Filter{}, Pagination{SortBy: []string{"resource_name"}, Direction: "DESC"})
		if err != nil {
			t.Fatal(err)
		}
		if got := resourceNames(desc); !reflect.DeepEqual(got, allDesc) {
			t.Fatalf("DESC order = %v, want %v", got, allDesc)
		}
	})

	t.Run("pagination applies with valid and unknown sortBy", func(t *testing.T) {
		page2, err := store.FetchNamespaceResourceResults(ctx, Filter{}, Pagination{Page: 2, Offset: 2, SortBy: []string{"resource_name"}, Direction: "ASC"})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := resourceNames(page2), []string{"res-pass", "res-skip"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("page 2 = %v, want %v", got, want)
		}

		unknownPage, err := store.FetchNamespaceResourceResults(ctx, Filter{}, Pagination{Page: 1, Offset: 2, SortBy: []string{"banana"}, Direction: "ASC"})
		if err != nil {
			t.Fatal(err)
		}
		if len(unknownPage) != 2 {
			t.Fatalf("unknown sortBy page len = %d, want 2", len(unknownPage))
		}
	})

	t.Run("policy report sortBy namespace and name", func(t *testing.T) {
		reports, err := store.FetchPolicyReports(ctx, Filter{}, Pagination{SortBy: []string{"namespace", "name"}, Direction: "DESC"})
		if err != nil {
			t.Fatal(err)
		}
		if len(reports) != 6 {
			t.Fatalf("got %d reports, want 6", len(reports))
		}
		if reports[0].Namespace != "ns-f" || reports[len(reports)-1].Namespace != "ns-a" {
			t.Fatalf("unexpected report order: first=%s last=%s", reports[0].Namespace, reports[len(reports)-1].Namespace)
		}
	})

	t.Run("results sortBy created DESC", func(t *testing.T) {
		res, err := store.FetchResults(ctx, true, Filter{}, Pagination{SortBy: []string{"created"}, Direction: "DESC"})
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != 6 {
			t.Fatalf("got %d results, want 6", len(res))
		}
		if res[0].Created != 600 || res[len(res)-1].Created != 100 {
			t.Fatalf("unexpected created order: first=%d last=%d", res[0].Created, res[len(res)-1].Created)
		}
	})

	sortCases := append([]string{"banana"}, unusualInputs...)
	for _, s := range sortCases {
		t.Run("sortBy ignored "+s, func(t *testing.T) {
			rows, err := store.FetchNamespaceResourceResults(ctx, Filter{}, Pagination{SortBy: []string{s}, Direction: "ASC"})
			if err != nil {
				t.Fatalf("FetchNamespaceResourceResults error = %v", err)
			}
			if got := sortedNames(rows); !reflect.DeepEqual(got, allSorted) {
				t.Fatalf("got %v, want %v", got, allSorted)
			}
		})
	}
}

func TestQueryParamsLabelKeys(t *testing.T) {
	ctx := context.Background()
	store, cleanup := seedQueryParamsStore(t)
	defer cleanup()

	allSorted := []string{"res-error", "res-fail", "res-pass", "res-skip", "res-unknown", "res-warn"}

	cases := []struct {
		name   string
		labels map[string]string
		want   []string
	}{
		{name: "dotted and slashed key", labels: map[string]string{"app.kubernetes.io/name": "alpha"}, want: []string{"res-pass"}},
		{name: "simple key", labels: map[string]string{"env": "prod"}, want: []string{"res-error"}},
		{name: "single quote in value", labels: map[string]string{"app.kubernetes.io/name": "a'b"}, want: []string{}},
		{name: "mixed invalid and valid key", labels: map[string]string{`x"`: "ignored", "app.kubernetes.io/name": "alpha"}, want: []string{"res-pass"}},
	}

	for _, input := range unusualInputs {
		want := []string{}
		if strings.ContainsAny(input, `"\`) {
			want = allSorted
		}
		cases = append(cases, struct {
			name   string
			labels map[string]string
			want   []string
		}{
			name:   "label key " + input,
			labels: map[string]string{input: "alpha"},
			want:   want,
		})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := store.FetchNamespaceResourceResults(ctx, Filter{ReportLabel: tc.labels}, Pagination{SortBy: []string{"resource_name"}, Direction: "ASC"})
			if err != nil {
				t.Fatalf("FetchNamespaceResourceResults error = %v", err)
			}
			if got := sortedNames(rows); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}

			count, err := store.CountNamespaceResourceResults(ctx, Filter{ReportLabel: tc.labels})
			if err != nil {
				t.Fatalf("CountNamespaceResourceResults error = %v", err)
			}
			if count != len(tc.want) {
				t.Fatalf("got count %d, want %d", count, len(tc.want))
			}
		})
	}
}

func TestQueryParamsProperties(t *testing.T) {
	ctx := context.Background()
	store, cleanup := seedQueryParamsStore(t)
	defer cleanup()

	cases := []struct {
		name     string
		property string
		want     []string
	}{
		{name: "dashed key", property: "owner-team", want: []string{"backend", "core", "platform", "sre"}},
		{name: "dotted and slashed key", property: "app.kubernetes.io/part-of", want: []string{"auth"}},
		{name: "dollar prefix", property: "$owner-team", want: []string{}},
		{name: "unknown key", property: "banana", want: []string{}},
	}

	for _, input := range unusualInputs {
		cases = append(cases, struct {
			name     string
			property string
			want     []string
		}{
			name:     "property " + input,
			property: input,
			want:     []string{},
		})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := store.FetchProperty(ctx, tc.property, Filter{})
			if err != nil {
				t.Fatalf("FetchProperty error = %v", err)
			}
			got := make([]string, len(rows))
			for i, r := range rows {
				got[i] = r.Property
			}
			sort.Strings(got)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
