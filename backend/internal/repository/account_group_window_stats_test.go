//go:build !red_old

package repository

import (
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestAccountGroupWindowStatsReadErrors(t *testing.T) {
	start := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	failure := errors.New("fixture query failed")
	columns := []string{"account_id", "group_id", "group_name", "requests", "tokens", "cost", "standard_cost", "user_cost"}
	for _, scenario := range []string{"query", "scan", "iteration", "empty"} {
		t.Run(scenario, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			expect := mock.ExpectQuery("SELECT .* FROM usage_logs .*GROUP BY account_id, group_id").WithArgs(start, end)
			rows := sqlmock.NewRows(columns)
			if scenario == "query" {
				expect.WillReturnError(failure)
			} else {
				if scenario != "empty" {
					rows.AddRow(11, 16, "fixture", 2, 3, 4, 5, 6)
					if scenario == "scan" {
						rows.AddRow(12, 16, "fixture", "invalid", 3, 4, 5, 6)
					} else {
						rows.AddRow(12, 16, "fixture", 2, 3, 4, 5, 6).RowError(1, failure)
					}
				}
				expect.WillReturnRows(rows).RowsWillBeClosed()
			}
			repo := &usageLogRepository{sql: db}
			result, err := repo.GetAccountGroupWindowStats(t.Context(), start, end)
			if scenario == "empty" {
				require.NoError(t, err)
				require.NotNil(t, result)
				require.Empty(t, result)
			} else {
				require.Error(t, err)
				require.Nil(t, result, "a failed read discards every row")
				if scenario != "scan" {
					require.ErrorIs(t, err, failure)
				}
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
