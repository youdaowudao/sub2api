package service

import (
	"context"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	GroupDeleteEmpty            = "empty"
	GroupDeleteWithoutMigration = "without_migration"
	GroupDeleteMigrate          = "migrate"
)

var (
	ErrInvalidGroupDeleteOptions       = infraerrors.BadRequest("INVALID_GROUP_DELETE_OPTIONS", "invalid group deletion options")
	ErrGroupHasBoundKeys               = infraerrors.Conflict("GROUP_HAS_BOUND_KEYS", "group now has bound API keys")
	ErrGroupMigrationTargetNotFound    = infraerrors.Conflict("GROUP_MIGRATION_TARGET_NOT_FOUND", "target group was deleted or does not exist")
	ErrGroupMigrationTargetUnsupported = infraerrors.BadRequest("GROUP_MIGRATION_TARGET_UNSUPPORTED", "target must be a standard group")
	ErrGroupMigrationSourceUnsupported = infraerrors.BadRequest("GROUP_MIGRATION_SOURCE_UNSUPPORTED", "source must be a standard group")
	ErrGroupMigrationTargetInactive    = infraerrors.BadRequest("GROUP_NOT_ACTIVE", "target group is not active")
	ErrGroupMigrationSameGroup         = infraerrors.BadRequest("SAME_GROUP", "target group must differ from source")
	ErrGroupBindingBusy                = infraerrors.Conflict("GROUP_BINDING_BUSY", "group is being changed; please retry")
)

type GroupDeleteOptions struct {
	Mode          string
	TargetGroupID int64
}

func (o GroupDeleteOptions) Validate() error {
	switch o.Mode {
	case GroupDeleteEmpty, GroupDeleteWithoutMigration:
		if o.TargetGroupID == 0 {
			return nil
		}
	case GroupDeleteMigrate:
		if o.TargetGroupID > 0 {
			return nil
		}
	}
	return ErrInvalidGroupDeleteOptions
}

type GroupDeletionImpact struct {
	Platform         string
	SubscriptionType string
	BoundKeyCount    int64
}

type GroupDeletionPreview struct {
	BoundKeyCount      int64         `json:"bound_key_count"`
	MigrationSupported bool          `json:"migration_supported"`
	Targets            []GroupOption `json:"targets"`
}

// GroupDeletionResult is internal to the service/repository; never serialize
// the authentication keys to a client or write them to logs.
type GroupDeletionResult struct {
	MigratedKeys                int64
	AuthKeys                    []string
	AffectedSubscriptionUserIDs []int64
}

type GroupDeletionRepository interface {
	GetDeletionImpact(ctx context.Context, id int64) (*GroupDeletionImpact, error)
	DeleteCascadeWithOptions(ctx context.Context, id int64, options GroupDeleteOptions, simpleMode bool) (*GroupDeletionResult, error)
}

func (s *adminServiceImpl) GetGroupDeletionPreview(ctx context.Context, id int64) (*GroupDeletionPreview, error) {
	repo, ok := s.groupRepo.(GroupDeletionRepository)
	if !ok {
		return nil, fmt.Errorf("group deletion preview is unavailable")
	}
	impact, err := repo.GetDeletionImpact(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.validateSimpleModeGroupAccess(&Group{Platform: impact.Platform}); err != nil {
		return nil, err
	}
	preview := &GroupDeletionPreview{
		BoundKeyCount:      impact.BoundKeyCount,
		MigrationSupported: impact.SubscriptionType == SubscriptionTypeStandard,
		Targets:            make([]GroupOption, 0),
	}
	if preview.BoundKeyCount > 0 && preview.MigrationSupported {
		groups, _, err := s.ListGroupOptions(ctx, GroupOptionsQuery{All: true, StandardOnly: true})
		if err != nil {
			return nil, err
		}
		for _, group := range groups {
			if group.ID != id {
				preview.Targets = append(preview.Targets, group)
			}
		}
	}
	return preview, nil
}

func (s *adminServiceImpl) DeleteGroupWithOptions(ctx context.Context, id int64, options GroupDeleteOptions) (int64, error) {
	if err := options.Validate(); err != nil {
		return 0, err
	}
	repo, ok := s.groupRepo.(GroupDeletionRepository)
	if !ok {
		return 0, fmt.Errorf("group deletion migration is unavailable")
	}
	result, err := repo.DeleteCascadeWithOptions(ctx, id, options, s.cfg != nil && s.cfg.RunMode == config.RunModeSimple)
	if err != nil {
		return 0, err
	}
	s.invalidateDeletedGroupCaches(ctx, id, result.AffectedSubscriptionUserIDs, result.AuthKeys)
	return result.MigratedKeys, nil
}
