package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/predicate"
	dbuser "github.com/Wei-Shaw/sub2api/ent/user"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// partner_site_id is a migration-managed relationship, like the scoped partial
// email index. Scope predicates belong in the SELECT before sorting or paging.
func mainSiteUser(s *entsql.Selector) {
	// SQLite fixtures are generated solely from Ent and contain only main users.
	if s.Dialect() == dialect.SQLite {
		// Ent combines this condition with the user ID for UpdateOne.
		// An empty selector leaves a nil operand in that conjunction.
		s.Where(entsql.ExprP("TRUE"))
		return
	}
	s.Where(entsql.IsNull(s.C("partner_site_id")))
}

func userSiteScope(ctx context.Context) predicate.User {
	if host := service.PartnerFromContext(ctx); host != nil {
		return func(s *entsql.Selector) { s.Where(entsql.EQ(s.C("partner_site_id"), host.ID)) }
	}
	return mainSiteUser
}

// Use identical lock names for registration and address changes on one site.
func scopeEmailLockKeys(ctx context.Context, keys []string) {
	if site := service.PartnerFromContext(ctx); site != nil {
		for i, key := range keys {
			keys[i] = fmt.Sprintf("site:%d:%s", site.ID, key)
		}
	}
}

// The same row is locked during opening and a main account email update.
func checkPartnerOwnerEmail(ctx context.Context, client *dbent.Client, email string) error {
	if site := service.PartnerFromContext(ctx); site != nil {
		var owner string
		err := scanSingleRow(ctx, client, `SELECT u.email FROM partner_sites s JOIN users u ON u.id=s.owner_id
     WHERE s.id=$1 AND s.state='active' AND u.deleted_at IS NULL AND u.status='active'
     AND EXISTS(SELECT 1 FROM settings WHERE key=$2 AND (value::jsonb->'enabled')='true'::jsonb AND `+partnerHasAddress+`)
     FOR UPDATE OF u`,
			[]any{site.ID, service.SettingKeyPartnerPolicy}, &owner)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrPartnerSiteNotFound
		}
		if err != nil {
			return err
		}
		if (&service.PartnerHost{OwnerEmail: owner}).OwnerEmailMatch(email) {
			return service.ErrEmailExists
		}
	}
	return nil
}

// Run after the main email UPDATE, inside the same transaction. Registration
// takes the same owner row lock before inserting a customer. Under READ COMMITTED
// this query sees every customer committed before that lock was acquired.
func checkOwnedSiteCustomerEmail(ctx context.Context, client *dbent.Client, ownerID int64, email string) error {
	if service.PartnerFromContext(ctx) != nil || client.Driver().Dialect() != dialect.Postgres {
		return nil
	}
	candidates := emailAliasPredicates(email)
	if len(candidates) == 0 {
		return nil
	}
	owned := func(sel *entsql.Selector) {
		sites := entsql.Table("partner_sites")
		sel.Where(entsql.In(sel.C("partner_site_id"), entsql.Select(sites.C("id")).From(sites).Where(entsql.EQ(sites.C("owner_id"), ownerID))))
	}
	rows, err := client.User.Query().Where(owned, dbuser.Or(candidates...)).Select(dbuser.FieldEmail).Strings(ctx)
	if err != nil {
		return err
	}
	check := service.PartnerHost{OwnerEmail: email}
	for _, customer := range rows {
		if check.OwnerEmailMatch(customer) {
			return service.ErrEmailExists
		}
	}
	return nil
}

// Create the customer in its original scope, never first as a main user. The
// user's existing transaction covers the registration event, IP and invitation.
func createPartnerCustomer(ctx context.Context, client *dbent.Client, site *service.PartnerHost, u *service.User) (*dbent.User, error) {
	if site.ID <= 0 || !site.Enabled || u.Role != service.RoleUser {
		return nil, service.ErrPartnerSiteNotFound
	}
	const stmt = `WITH customer AS (
 INSERT INTO users(partner_site_id,email,password_hash,role,status,concurrency,rpm_limit,restrict_public_groups,
                 signup_source,balance,username,notes,created_at,updated_at)
 VALUES($1,$2,$3,'user','active',$4,$5,true,'email',0,'','',now(),now())
 RETURNING id,created_at,updated_at
 ), event AS (
 INSERT INTO partner_events(site_id,actor_id,action,after_data,client_ip)
 SELECT $1,id,'register',jsonb_build_object('customer_id',id),NULLIF($6,'')::inet FROM customer
 ) SELECT id,created_at,updated_at FROM customer`
	created := &dbent.User{Email: u.Email, Role: service.RoleUser, Status: service.StatusActive,
		Concurrency: site.RegistrationDefault(service.SettingKeyDefaultConcurrency),
		RpmLimit:    site.RegistrationDefault(service.SettingKeyDefaultUserRPMLimit), RestrictPublicGroups: true, SignupSource: "email"}
	created.PasswordHash = u.PasswordHash
	ip, _, _ := service.RegistrationActivityFromContext(ctx)
	err := scanSingleRow(ctx, client, stmt, []any{site.ID, u.Email, u.PasswordHash, created.Concurrency, created.RpmLimit, ip}, &created.ID, &created.CreatedAt, &created.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("create partner customer: %w", err)
	}
	return created, nil
}
