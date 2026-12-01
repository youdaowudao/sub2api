//go:build unit && !red_old

package handler

import "github.com/Wei-Shaw/sub2api/internal/service"

func filterPlazaVisibleGroups(
	groups []service.PlazaGroup,
	allowedGroups map[int64]struct{},
	restrictPublicGroups bool,
) []service.PlazaGroup {
	visible := make([]service.PlazaGroup, 0, len(groups))
	for _, g := range groups {
		if plazaGroupVisible(g.ID, g.IsExclusive, allowedGroups, restrictPublicGroups) {
			visible = append(visible, g)
		}
	}
	return visible
}
