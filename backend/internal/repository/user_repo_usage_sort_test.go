//go:build unit

package repository

import (
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

func TestUserListUsageSortSQL(t *testing.T) {
	for _, key := range []string{"usage_today", "usage_total", "usage_anthropic_today", "usage_openai_total", "usage_gemini_today", "usage_antigravity_total", "id", "email", "usage_unknown"} {
		for _, direction := range []string{"asc", "desc"} {
			t.Run(key+"_"+direction, func(t *testing.T) {
				query := entsql.Dialect(dialect.Postgres).Select("id").From(entsql.Table("users")).Limit(2).Offset(2)
				for _, order := range userListOrder(pagination.PaginationParams{SortBy: key, SortOrder: direction}) {
					order(query)
				}
				statement, _ := query.Query()
				if key == "id" || key == "email" || key == "usage_unknown" {
					require.NotContains(t, statement, "usage_logs", "ordinary and permission-fallback ordering must not aggregate usage")
				} else {
					require.Equal(t, 1, strings.Count(statement, "SUM(ul.actual_cost)"))
					require.Contains(t, statement, "LEFT JOIN")
					require.Less(t, strings.Index(statement, "ORDER BY"), strings.Index(statement, "LIMIT"), "usage sort must precede page slicing")
				}
			})
		}
	}
}
