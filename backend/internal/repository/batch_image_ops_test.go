package repository

import (
	"context"
	"errors"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestBatchImageSubmitFailureUpdateSurvivesAuditAppendFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	auditErr := errors.New("fixture audit append failed")
	mock.ExpectExec("UPDATE batch_image_jobs").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO batch_image_events").WillReturnError(auditErr)
	repo := NewBatchImageRepository(db)
	err = repo.RecordBatchImageJobSubmitFailure(context.Background(), "batch_fixture", "FIXTURE", "failed", true)
	var applied *service.BatchImageSubmitFailureAppliedError
	require.ErrorAs(t, err, &applied)
	require.ErrorIs(t, err, auditErr)
	require.NoError(t, mock.ExpectationsWereMet())
}
