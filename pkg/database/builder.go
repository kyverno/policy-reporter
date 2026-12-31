package database

import (
	"context"
	"fmt"
	"strings"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect"

	"github.com/kyverno/policy-reporter/pkg/openreports"
)

type QueryBuilder struct {
	query *bun.SelectQuery
}

func (q *QueryBuilder) Filter(column string, values []string) *QueryBuilder {
	if len(values) > 1 {
		q.query.Where(column+" IN (?)", bun.List(values))
	} else if len(values) == 1 {
		q.query.Where(column+" = ?", values[0])
	}

	return q
}

func (q *QueryBuilder) Scoped(scoped bool) *QueryBuilder {
	if scoped {
		return q.NamespaceScope()
	}

	return q.ClusterScope()
}

func (q *QueryBuilder) FilterValue(column string, value string) *QueryBuilder {
	if value != "" {
		q.query.Where(column+" = ?", value)
	}

	return q
}

func (q *QueryBuilder) WithEmpty(column string) *QueryBuilder {
	q.query.Where(column + " = ''")

	return q
}

func (q *QueryBuilder) WithNotEmpty(column string) *QueryBuilder {
	q.query.Where(column + " != ''")

	return q
}

func (q *QueryBuilder) Exclude(filter Filter, prefix string) *QueryBuilder {
	if filter.ResourceID == "" && len(filter.Kinds) == 0 && len(filter.Exclude) > 0 {
		for source, kind := range filter.Exclude {
			q.query.Where(fmt.Sprintf("(%s.source != ? OR (%s.source = ? AND %s.resource_kind NOT IN (?)))", prefix, prefix, prefix), source, source, bun.List(kind))
		}
	}

	return q
}

func (q *QueryBuilder) ResourceSearch(value string) *QueryBuilder {
	if value != "" {
		q.query.Where(`(resource_name LIKE ?0 OR LOWER(resource_kind) = LOWER(?1))`, "%"+value+"%", value)
	}

	return q
}

func (q *QueryBuilder) PolicySearch(value string) *QueryBuilder {
	if value != "" {
		q.query.Where(`(f.policy LIKE ?0 OR f.severity LIKE ?0 OR LOWER(f.resource_kind) = LOWER(?1))`, "%"+value+"%", value)
	}

	return q
}

func (q *QueryBuilder) ResultSearch(value string) *QueryBuilder {
	if value != "" {
		q.query.Where(`(resource_namespace LIKE ?0 OR resource_name LIKE ?0 OR policy LIKE ?0 OR rule LIKE ?0 OR severity = ?1 OR result = ?1 OR LOWER(resource_kind) = LOWER(?1))`, "%"+value+"%", value)
	}

	return q
}

func (q *QueryBuilder) FilterMap(columns map[string][]string) *QueryBuilder {
	for column, values := range columns {
		if len(values) > 1 {
			q.query.Where(column+" IN (?)", bun.List(values))
		} else if len(values) == 1 {
			q.query.Where(column+" = ?", values[0])
		}
	}

	return q
}

func (q *QueryBuilder) FilterOptionalNamespaces(values []string) *QueryBuilder {
	if len(values) > 1 {
		q.query.Where("(resource_namespace IN (?) OR resource_namespace = '')", bun.List(values))
	} else if len(values) == 1 {
		q.query.Where("(resource_namespace = ? OR resource_namespace = '')", values[0])
	}

	return q
}

func (q *QueryBuilder) NamespaceScope() *QueryBuilder {
	q.query.Where("resource_namespace != ''")

	return q
}

func (q *QueryBuilder) ClusterScope() *QueryBuilder {
	q.query.Where("resource_namespace = ''")

	return q
}

func (q *QueryBuilder) Scan(ctx context.Context, dest ...any) error {
	return q.query.Scan(ctx, dest...)
}

func (q *QueryBuilder) Columns(columns ...string) *QueryBuilder {
	q.query.Column(columns...)

	return q
}

func (q *QueryBuilder) ColumnExpr(query string, args ...any) *QueryBuilder {
	q.query.ColumnExpr(query, args...)

	return q
}

func (q *QueryBuilder) Distinct() *QueryBuilder {
	q.query.Distinct()

	return q
}

func (q *QueryBuilder) Group(columns ...string) *QueryBuilder {
	q.query.Group(columns...)

	return q
}

func (q *QueryBuilder) Order(orders ...string) *QueryBuilder {
	q.query.Order(orders...)

	return q
}

func (q *QueryBuilder) SelectStatusSummaries() *QueryBuilder {
	q.query.ColumnExpr("SUM(res.pass) as pass, SUM(res.warn) as warn, SUM(res.fail) as fail, SUM(res.error) as error, SUM(res.skip) as skip")

	return q
}

var allowedStatusColumns = map[string]bool{
	openreports.StatusPass:  true,
	openreports.StatusWarn:  true,
	openreports.StatusFail:  true,
	openreports.StatusError: true,
	openreports.StatusSkip:  true,
}

var allowedSeverityColumns = map[string]bool{
	openreports.SeverityInfo:     true,
	openreports.SeverityLow:      true,
	openreports.SeverityMedium:   true,
	openreports.SeverityHigh:     true,
	openreports.SeverityCritical: true,
	"unknown":                    true,
}

func (q *QueryBuilder) hasAnyColumn(values []string, allowed map[string]bool) *QueryBuilder {
	if len(values) == 0 {
		return q
	}

	cols := make([]string, 0, len(values))
	for _, v := range values {
		key := strings.ToLower(v)
		if allowed[key] {
			cols = append(cols, key)
		}
	}
	if len(cols) == 0 {
		return q
	}

	q.query.Where("(" + strings.Join(cols, "+") + ") > 0")

	return q
}

func (q *QueryBuilder) HasStatusResults(status []string) *QueryBuilder {
	return q.hasAnyColumn(status, allowedStatusColumns)
}

func (q *QueryBuilder) HasSeverityResults(severities []string) *QueryBuilder {
	return q.hasAnyColumn(severities, allowedSeverityColumns)
}

func (q *QueryBuilder) SelectSeveritySummaries() *QueryBuilder {
	q.query.ColumnExpr("SUM(res.info) as info, SUM(res.low) as low, SUM(res.medium) as medium, SUM(res.high) as high, SUM(res.critical) as critical, SUM(res.unknown) as unknown")

	return q
}

func (q *QueryBuilder) Pagination(pagination Pagination) *QueryBuilder {
	direction := "ASC"
	if strings.EqualFold(pagination.Direction, "DESC") {
		direction = "DESC"
	}

	if tm, ok := q.query.GetModel().(bun.TableModel); ok && tm.Table() != nil {
		table := tm.Table()
		for _, sort := range pagination.SortBy {
			if table.HasField(sort) {
				q.query.OrderExpr("? "+direction, bun.Ident(sort))
			}
		}
	}

	if pagination.Page == 0 || pagination.Offset == 0 {
		return q
	}

	q.query.Limit(pagination.Offset)
	q.query.Offset((pagination.Page - 1) * pagination.Offset)

	return q
}

func (q *QueryBuilder) FilterReportLabels(labels map[string]string) *QueryBuilder {
	if len(labels) == 0 {
		return q
	}

	valid := make(map[string]string, len(labels))
	for key, value := range labels {
		if !strings.ContainsAny(key, `"\`) {
			valid[key] = value
		}
	}
	if len(valid) == 0 {
		return q
	}

	q.query.Join("JOIN policy_report AS pr ON pr.id = policy_report_id")

	isPG := q.query.Dialect().Name() == dialect.PG
	for key, value := range valid {
		if isPG {
			q.query.Where("(pr.labels->>?) = ?", key, value)
		} else {
			q.query.Where("json_extract(pr.labels, ?) = ?", `$."`+key+`"`, value)
		}
	}

	return q
}

func (q *QueryBuilder) GetQuery() *bun.SelectQuery {
	return q.query
}

func FromQuery(query *bun.SelectQuery) *QueryBuilder {
	return &QueryBuilder{query: query}
}

func CountResult(c int64, err error) (int, error) {
	return int(c), err
}

func NewFilterQuery(db *bun.DB, column string) *QueryBuilder {
	return &QueryBuilder{
		query: db.
			NewSelect().
			TableExpr("policy_report_filter as f").
			Column(column).
			Distinct().
			Order(column + " ASC").
			Where(column + " != ''"),
	}
}

func NewResourceQuery(db *bun.DB) *QueryBuilder {
	return &QueryBuilder{
		query: db.NewSelect().TableExpr("policy_report_resource as res").Distinct(),
	}
}
