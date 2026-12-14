package adminaccess

import (
	"context"
	"slices"
)

const GroupFullPermission = "groups.full"
const VideoFullPermission = "video.full"

func (r Rule) GroupFull() bool {
	return !r.AllGroups && !r.IncludeUngrouped && len(r.GroupIDs) > 0 && slices.Contains(r.Permissions, GroupFullPermission)
}

// The scope comes from the operation definition, never from a client prefix.
func (r Rule) Grants(permission string) bool {
	if slices.Contains(r.Permissions, permission) {
		return true
	}
	if !r.GroupFull() {
		return false
	}
	for _, d := range definitions {
		if d.ID == permission {
			return d.Scope == "group" || d.Scope == "account"
		}
	}
	return false
}

func (p Policy) HasGroupFull(id int64) bool {
	return id > 0 && slices.ContainsFunc(p.Rules, func(r Rule) bool { return r.GroupFull() && slices.Contains(r.GroupIDs, id) })
}

func (p Policy) HasGroups() bool    { return slices.ContainsFunc(p.Rules, Rule.GroupFull) }
func (p Policy) HasVideoFull() bool { return slices.Contains(p.GlobalPermissions, VideoFullPermission) }
func (p Policy) VideoFullFor(id int64) bool {
	return id > 0 && (p.HasVideoFull() || p.HasGroupFull(id))
}

// MayChangeAllGroups protects public account fields, including shared accounts.
func (p Policy) MayChangeAllGroups(ids []int64) bool {
	return len(ids) > 0 && !slices.ContainsFunc(ids, func(id int64) bool { return !p.HasGroupFull(id) })
}

func (p Policy) LegacyAllows(permission string, a Account) bool {
	for _, r := range p.Rules {
		if !r.GroupFull() && slices.Contains(r.Permissions, permission) && r.Matches(a) {
			return true
		}
	}
	return false
}

func GlobalVideo(ctx context.Context) bool {
	p := RestrictedFromContext(ctx)
	return p != nil && p.Policy.HasVideoFull()
}

func VideoOperator(ctx context.Context) bool {
	p := RestrictedFromContext(ctx)
	return p != nil && (p.Policy.HasVideoFull() || p.Policy.HasGroups())
}

// Only server route registration can bind a request to an operations domain.
type OperationDomain int

const (
	GroupResource OperationDomain = iota + 1
	GroupCollection
	AccountBatch
	VideoResource
	VideoGlobal
)

type domainKey struct{}

func WithOperationDomain(ctx context.Context, domain OperationDomain) context.Context {
	return context.WithValue(ctx, domainKey{}, domain)
}
func Domain(ctx context.Context) OperationDomain {
	d, _ := ctx.Value(domainKey{}).(OperationDomain)
	return d
}
func (p Policy) AllowsDomain(d OperationDomain, groupID int64) bool {
	switch d {
	case GroupResource:
		return p.HasGroupFull(groupID)
	case GroupCollection:
		return p.HasGroups()
	case VideoResource:
		return p.HasVideoFull() || p.HasGroups()
	case VideoGlobal:
		return p.HasVideoFull()
	}
	return false
}

type groupAccountKey struct{}

// Select ordinary account validation for group operations without activating
// dormant accounts.full grants or changing the identity used by audit.
func WithGroupAccountContract(ctx context.Context) context.Context {
	p := RestrictedFromContext(ctx)
	if p == nil || !IsAccountDomain(ctx) || !p.Policy.HasGroups() {
		return ctx
	}
	selected := *p
	selected.Policy.Rules = p.Policy.RulesFor(GroupFullPermission)
	return context.WithValue(ctx, groupAccountKey{}, &selected)
}

func GroupAccountContract(ctx context.Context) bool {
	actor, _ := ctx.Value(groupAccountKey{}).(*Principal)
	return actor != nil && FromContext(ctx) != nil && actor.KeyID == FromContext(ctx).KeyID
}
