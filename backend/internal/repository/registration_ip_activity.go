package repository

import (
	"context"
	"fmt"
	"net/netip"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// The conflict condition is evaluated after PostgreSQL acquires the row lock.
// clock_timestamp (not transaction start time) handles a waiter crossing the
// rolling window. The caller's original user-creation transaction owns this write.
const recordRegistrationActivitySQL = `
INSERT INTO registration_ip_activity (client_ip, last_registered_at, partner_site_id)
VALUES ($1::inet, clock_timestamp(), $3)
ON CONFLICT (partner_site_id,client_ip) DO UPDATE
SET last_registered_at = GREATEST(registration_ip_activity.last_registered_at, clock_timestamp())
WHERE $2::boolean OR registration_ip_activity.last_registered_at <= clock_timestamp() - INTERVAL '24 hours'`

func canonicalRegistrationActivityIP(address string) (string, error) {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.Zone() != "" {
		return "", fmt.Errorf("invalid registration address")
	}
	return ip.Unmap().String(), nil
}

func (r *userRepository) HasRecentRegistration(ctx context.Context, address string) (bool, error) {
	canonical, err := canonicalRegistrationActivityIP(address)
	if err != nil {
		return false, err
	}
	if r == nil || r.sql == nil {
		return false, fmt.Errorf("registration activity query unavailable")
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT EXISTS (SELECT 1 FROM registration_ip_activity
WHERE client_ip = $1::inet AND partner_site_id=$2 AND last_registered_at > clock_timestamp() - INTERVAL '24 hours')`, canonical, service.PartnerSiteID(ctx))
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return false, err
		}
		return false, fmt.Errorf("registration activity query returned no result")
	}
	var exists bool
	if err := rows.Scan(&exists); err != nil {
		return false, err
	}
	return exists, rows.Err()
}

func recordRegistrationActivity(ctx context.Context, txClient *dbent.Client) error {
	address, dualVerified, enabled := service.RegistrationActivityFromContext(ctx)
	if !enabled || address == "" {
		return nil
	}
	canonical, err := canonicalRegistrationActivityIP(address)
	if err != nil {
		return service.ErrRegistrationVerificationUnavailable.WithCause(err)
	}
	if txClient == nil {
		return service.ErrRegistrationVerificationUnavailable.WithCause(fmt.Errorf("registration activity transaction unavailable"))
	}
	// txClient is the transaction-bound client from userRepository.create, not
	// the shared connection pool. ExecContext never falls back to a bare DB.
	result, err := txClient.ExecContext(ctx, recordRegistrationActivitySQL, canonical, dualVerified, service.PartnerSiteID(ctx))
	if err != nil {
		return service.ErrRegistrationVerificationUnavailable.WithCause(fmt.Errorf("record registration activity: %w", err))
	}
	n, err := result.RowsAffected()
	if err != nil {
		return service.ErrRegistrationVerificationUnavailable.WithCause(err)
	}
	if n == 0 {
		return service.ErrRegistrationVerificationRequired
	}
	if n != 1 {
		return service.ErrRegistrationVerificationUnavailable.WithCause(fmt.Errorf("unexpected registration activity result: %d", n))
	}
	return nil
}

// DeleteExpiredRegistrationActivity runs on the existing retention schedule,
// even when users choose permanent audit log retention.
func (r *auditLogRepository) DeleteExpiredRegistrationActivity(ctx context.Context) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("registration activity cleanup unavailable")
	}
	_, err := r.db.ExecContext(ctx, `DELETE FROM registration_ip_activity
WHERE last_registered_at <= statement_timestamp() - INTERVAL '24 hours'`)
	return err
}
