package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

type VideoSettingsSource struct {
	AccountID         int64                     `json:"account_id"`
	Name              string                    `json:"name"`
	Status            string                    `json:"status"`
	BaseModel         string                    `json:"base_model,omitempty"`
	GroupIDs          []int64                   `json:"group_ids,omitempty"`
	Groups            []VideoCatalogGroupRef    `json:"groups,omitempty"`
	VideosConfigured  bool                      `json:"videos_configured"`
	HasSettingsObject bool                      `json:"has_settings_object"`
	HasValidRoute     bool                      `json:"has_valid_route"`
	SpecState         string                    `json:"spec_state"`
	SpecIssue         string                    `json:"spec_issue,omitempty"`
	Defaults          map[string]any            `json:"defaults"`
	Overrides         map[string]map[string]any `json:"overrides"`
	BaseModels        []string                  `json:"base_models,omitempty"`
	ExpectedRevision  string                    `json:"expected_revision"`
}

type VideoSettingsPatch struct {
	ExpectedGroupIDs     []int64               `json:"expected_group_ids,omitempty"`
	ExpectedCostRevision string                `json:"expected_cost_revision,omitempty"`
	CostRules            []VideoRelayPriceRule `json:"cost_rules,omitempty"`
	GroupID              int64                 `json:"group_id"`
	Target               string                `json:"target"`
	BaseModel            string                `json:"base_model,omitempty"`
	ExpectedRevision     string                `json:"expected_revision"`
	Spec                 map[string]any        `json:"spec"`
}
type VideoSettingsResult struct {
	ExpectedCostRevision string         `json:"expected_cost_revision,omitempty"`
	AccountID            int64          `json:"account_id"`
	UpdatedAt            time.Time      `json:"updated_at"`
	CurrentSpec          map[string]any `json:"current_spec"`
	ExpectedRevision     string         `json:"expected_revision"`
}

var errVideoSettingsUnavailable = infraerrors.BadRequest("VIDEO_SETTINGS_UNAVAILABLE", "此账号尚未配置可编辑的视频设置，请在原账号管理完善后刷新；本次未保存")
var errVideoSettingsConflict = infraerrors.Conflict("VIDEO_SETTINGS_CONFLICT", "账号配置或分组已变化，本次未保存，请刷新后重新修改")
var errVideoSettingsInvalid = infraerrors.BadRequest("VIDEO_SETTINGS_INVALID", "视频规格无效或账号其他已保存设置异常，本次未保存，请核对规格；如仍失败请在原账号管理处理")

func videoSettingsKeys() []string {
	return append(slices.Clone(videoRelayLocalSpecKeys), "reference_upstream_limits")
}

// Converting individual fields into typed values prevents malformed legacy
// nested objects or unknown keys from escaping into the management response.
func safeVideoSettingsRow(row map[string]any, defaults bool) (map[string]any, string) {
	out := map[string]any{}
	issue := ""
	for _, key := range videoSettingsKeys() {
		v, ok := row[key]
		if !ok {
			continue
		}
		if v == nil {
			issue = key
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			issue = key
			continue
		}
		var target any
		switch key {
		case "resolutions":
			target = new([]string)
		case "allowed_seconds":
			target = new([]int)
		case "min_seconds", "max_seconds", "default_seconds":
			target = new(int)
		case "models_by_seconds":
			target = new(map[string]string)
		case "reference_format":
			target = new(string)
		case "reference_limits":
			target = new(VideoRelayReferenceLimits)
		case "reference_upstream_limits":
			target = new(videoRelayReferenceUpstreamLimits)
		}
		if target == nil {
			continue
		}
		if adminaccess.DecodeStrictJSON(b, target) != nil {
			issue = key
			// Keep known, well-typed values available for correcting legacy
			// reference objects; do not return unknown fields.
			if json.Unmarshal(b, target) != nil {
				continue
			}
		}
		if format, ok := target.(*string); ok && key == "reference_format" && !validVideoRelayReferenceFormat(*format, defaults) {
			issue = key
			continue
		}
		if limits, ok := target.(*VideoRelayReferenceLimits); ok && limits.ReferenceResolutions == nil {
			limits.ReferenceResolutions = []string{}
		}
		if key == "reference_upstream_limits" {
			if _, err := normalizeVideoRelayReferenceUpstreamLimits(v); err != nil {
				issue = key
			}
		}
		out[key] = target
	}
	return out, issue
}

func videoSourceForGroup(ctx context.Context, a *Account, cfg *config.Config, id int64) VideoSettingsSource {
	source := videoSettingsSource(a, cfg)
	if p := adminaccess.RestrictedFromContext(ctx); p != nil && !p.Policy.HasVideoFull() && p.Policy.HasGroupFull(id) {
		source.GroupIDs = slices.DeleteFunc(source.GroupIDs, func(id int64) bool { return !p.Policy.HasGroupFull(id) })
		source.Groups = slices.DeleteFunc(source.Groups, func(g VideoCatalogGroupRef) bool { return !p.Policy.HasGroupFull(g.ID) })
	}
	return source
}

func videoSettingsSource(a *Account, cfg *config.Config) VideoSettingsSource {
	configured, _ := a.openAIEndpointCapabilitySet()
	raw, ok := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey])
	_, _, routeErr := (&OpenAIGatewayService{cfg: cfg}).videoRelayRouteConfig(a)
	safeDefaults, issue := safeVideoSettingsRow(raw, true)
	out := VideoSettingsSource{
		AccountID: a.ID, Name: a.Name, Status: a.Status, GroupIDs: slices.Clone(a.GroupIDs),
		VideosConfigured: configured[string(OpenAIEndpointCapabilityVideos)], HasSettingsObject: ok,
		HasValidRoute: routeErr == nil && !a.IsShadow(), SpecState: "missing",
		Defaults: safeDefaults, Overrides: map[string]map[string]any{},
	}
	for _, g := range a.Groups {
		if g != nil {
			out.Groups = append(out.Groups, videoGroupRef(g))
		}
	}
	if a.HasOpenAIVideoRelaySettings() {
		out.SpecState = "invalid"
	}
	if ok {
		if _, valid := a.OpenAIVideoRelaySettings(); valid && issue == "" {
			out.SpecState = "valid"
		} else {
			if issue == "" {
				issue = "output_or_reference"
			}
			out.SpecIssue = issue
		}
	}
	bases := map[string]bool{}
	for _, model := range a.GetModelMapping() {
		if validVideoPresentationID(model) {
			bases[model] = true
		}
	}
	overrides, validOverrides := videoRelayObject(raw["model_overrides"])
	if _, exists := raw["model_overrides"]; exists && !validOverrides {
		out.SpecState = "invalid"
		out.SpecIssue = "model_overrides"
	}
	for model, value := range overrides {
		if !validVideoPresentationID(model) {
			continue
		}
		if row, ok := videoRelayObject(value); ok {
			projected, bad := safeVideoSettingsRow(row, false)
			out.Overrides[model] = projected
			bases[model] = true
			if _, valid := a.VideoRelaySettingsForModel(model); !valid || bad != "" {
				out.SpecState = "invalid"
				if bad == "" {
					bad = "output_or_reference"
				}
				out.SpecIssue = bad
			}
		} else {
			out.SpecState = "invalid"
			out.SpecIssue = "model_overrides"
		}
	}
	out.BaseModels = slices.Sorted(maps.Keys(bases))
	// Same limited projection is available on scheduler snapshots, selector
	// rows and the locked live account. Do not include secret or runtime state.
	material, _ := json.Marshal([]any{a.ID, a.Platform, a.Type, a.IsShadow(), configured, a.GetModelMapping(),
		VideoRelaySchedulerProjection(a.Credentials[OpenAIVideoRelayCredentialsKey]), a.HasOpenAIVideoRelaySettings(),
		strings.TrimSpace(a.GetCredential("base_url")), out.HasValidRoute})
	hash := sha256.Sum256(material)
	out.ExpectedRevision = hex.EncodeToString(hash[:])
	return out
}

func videoCostRevision(a *Account, base string) (string, bool) {
	raw, ok := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return "", false
	}
	row, ok := videoRelayOverride(raw, base)
	if !ok {
		return "", false
	}
	_, explicit := row["cost_rules"]
	ids := slices.Clone(a.GroupIDs)
	slices.Sort(ids)
	// The DB projection uses generic JSON while a freshly normalized row uses typed rules.
	b, err := json.Marshal([]any{a.ID, base, ids, explicit, row["cost_rules"], raw["cost_rules"]})
	var canonical []any
	if err != nil || json.Unmarshal(b, &canonical) != nil {
		return "", false
	}
	b, _ = json.Marshal(canonical)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), explicit
}
func replaceVideoSettingsFields(old map[string]any, submitted map[string]any, keys []string) map[string]any {
	out := maps.Clone(old)
	if out == nil {
		out = map[string]any{}
	}
	for _, key := range keys {
		delete(out, key)
	}
	maps.Copy(out, submitted)
	return out
}

// The spec and cost targets have disjoint write sets. Normalization validates the complete candidate but only the target
// explicit fields are copied back to the original configuration.
func applyVideoSettingsPatch(a *Account, patch VideoSettingsPatch, cfg *config.Config) (map[string]any, bool, error) {
	source := videoSettingsSource(a, cfg)
	if !source.VideosConfigured || !source.HasSettingsObject || !source.HasValidRoute || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey {
		return nil, false, errVideoSettingsUnavailable
	}
	groupOK := false
	for _, g := range a.Groups {
		if g != nil && g.ID == patch.GroupID && isVideoRelayGroupPlatform(g.Platform) && !g.IsSubscriptionType() {
			groupOK = true
			break
		}
	}
	if !groupOK || patch.ExpectedRevision == "" || source.ExpectedRevision != patch.ExpectedRevision {
		return nil, false, errVideoSettingsConflict
	}
	if patch.ExpectedGroupIDs != nil && !videoRelayEqualBindings(a.GroupIDs, patch.ExpectedGroupIDs) {
		return nil, false, errVideoSettingsConflict
	}
	defaults := patch.Target == "defaults"
	cost := patch.Target == "cost_override"
	keys := videoSettingsKeys()
	if cost {
		rev, _ := videoCostRevision(a, patch.BaseModel)
		if source.SpecState != "valid" || !validVideoPresentationID(patch.BaseModel) || !slices.Contains(source.BaseModels, patch.BaseModel) || rev == "" || rev != patch.ExpectedCostRevision {
			return nil, false, errVideoSettingsConflict
		}
		if patch.Spec != nil || len(patch.CostRules) == 0 {
			return nil, false, errVideoSettingsInvalid
		}
		keys = []string{"cost_rules"}
		patch.Spec = map[string]any{"cost_rules": patch.CostRules}
	} else if patch.ExpectedCostRevision != "" || patch.CostRules != nil || patch.Spec == nil || (defaults && patch.BaseModel != "") || (!defaults && (patch.Target != "override" || !validVideoPresentationID(patch.BaseModel))) {
		return nil, false, errVideoSettingsInvalid
	}
	for key, v := range patch.Spec {
		if !slices.Contains(keys, key) || v == nil {
			return nil, false, errVideoSettingsInvalid
		}
	}
	raw, _ := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey])
	candidateRoot := maps.Clone(raw)
	overrides, _ := videoRelayObject(raw["model_overrides"])
	var old map[string]any
	if defaults {
		old = raw
		candidateRoot = replaceVideoSettingsFields(raw, patch.Spec, keys)
	} else {
		row, valid := videoRelayOverride(raw, patch.BaseModel)
		if !valid {
			return nil, false, errVideoSettingsInvalid
		}
		old = row
		candidateRows := maps.Clone(overrides)
		if candidateRows == nil {
			candidateRows = map[string]any{}
		}
		candidateRows[patch.BaseModel] = replaceVideoSettingsFields(old, patch.Spec, keys)
		candidateRoot["model_overrides"] = candidateRows
	}
	// JSON deep copy: shared originals must not be mutated even when a
	// legacy normalizer updates related credentials during validation.
	payload, err := json.Marshal(a.Credentials)
	if err != nil {
		return nil, false, errVideoSettingsInvalid
	}
	var candidate map[string]any
	if json.Unmarshal(payload, &candidate) != nil {
		return nil, false, errVideoSettingsInvalid
	}
	b, err := json.Marshal(candidateRoot)
	if err != nil {
		return nil, false, errVideoSettingsInvalid
	}
	var candidateCopy map[string]any
	if json.Unmarshal(b, &candidateCopy) != nil {
		return nil, false, errVideoSettingsInvalid
	}
	candidate[OpenAIVideoRelayCredentialsKey] = candidateCopy
	if err := NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, candidate); err != nil {
		for _, reason := range []error{errFitH3Limits, errFitH3Seconds, errFitH3Resolution} {
			if errors.Is(err, reason) {
				return nil, false, infraerrors.BadRequest("VIDEO_SETTINGS_INVALID", reason.Error())
			}
		}
		if errors.Is(err, errVideoRelaySingleSourceLimits) {
			return nil, false, infraerrors.BadRequest("VIDEO_SETTINGS_INVALID", "单段源视频必须恰好允许一段视频且不能混用其他素材，本次未保存，请核对素材设置")
		}
		return nil, false, errVideoSettingsInvalid
	}
	norm, _ := videoRelayObject(candidate[OpenAIVideoRelayCredentialsKey])
	if !defaults {
		norm, _ = videoRelayOverride(norm, patch.BaseModel)
	}
	normalized := map[string]any{}
	for _, key := range keys {
		if v, ok := norm[key]; ok {
			normalized[key] = v
		}
	}
	updated := replaceVideoSettingsFields(old, normalized, keys)
	final := maps.Clone(raw)
	if defaults {
		final = updated
	} else {
		rows := maps.Clone(overrides)
		if rows == nil {
			rows = map[string]any{}
		}
		if len(updated) == 0 {
			delete(rows, patch.BaseModel)
		} else {
			rows[patch.BaseModel] = updated
		}
		if len(rows) == 0 {
			delete(final, "model_overrides")
		} else {
			final["model_overrides"] = rows
		}
	}
	before, err := json.Marshal(raw)
	if err != nil {
		return nil, false, errVideoSettingsInvalid
	}
	after, err := json.Marshal(final)
	if err != nil {
		return nil, false, errVideoSettingsInvalid
	}
	if bytes.Equal(before, after) {
		current, _ := safeVideoSettingsRow(norm, defaults)
		return current, false, nil
	}
	credentials := maps.Clone(a.Credentials)
	credentials[OpenAIVideoRelayCredentialsKey] = final
	a.Credentials = credentials
	invalidateVideoRelayEvidenceProof(a)
	current, _ := safeVideoSettingsRow(norm, defaults)
	return current, true, nil
}

type videoSettingsRepository interface {
	GetVideoSettingsAccountForUpdate(context.Context, int64) (*Account, error)
	PatchVideoSettingsLocked(context.Context, *Account) error
	ScopedAdminCommitted(context.Context, int64, bool)
}

func (s *adminServiceImpl) PatchAccountVideoSettings(ctx context.Context, id int64, patch VideoSettingsPatch) (VideoSettingsResult, error) {
	if adminaccess.AccountRestrictedFromContext(ctx) != nil && !adminaccess.VideoOperator(ctx) {
		return VideoSettingsResult{}, infraerrors.Forbidden("VIDEO_SETTINGS_FORBIDDEN", "无权修改视频规格")
	}
	if err := s.ValidateSimpleModeGroupOperation(AdminGroupOperationCompositeRoute); err != nil {
		return VideoSettingsResult{}, err
	}
	repo, ok := s.accountRepo.(videoSettingsRepository)
	if !ok || s.entClient == nil {
		return VideoSettingsResult{}, infraerrors.ServiceUnavailable("VIDEO_SETTINGS_UNAVAILABLE", "视频规格服务暂不可用")
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return VideoSettingsResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	txctx := dbent.NewTxContext(ctx, tx)
	a, err := repo.GetVideoSettingsAccountForUpdate(txctx, id)
	if err != nil {
		return VideoSettingsResult{}, err
	}
	if p := adminaccess.RestrictedFromContext(ctx); p != nil && !p.Policy.HasVideoFull() && (!p.Policy.HasGroupFull(patch.GroupID) || !p.Policy.MayChangeAllGroups(a.GroupIDs)) {
		if patch.Target == "cost_override" || adminaccess.StandardAccountPrincipal(ctx) == nil || !p.Policy.LegacyAllows(adminaccess.AccountFullPermission, scopedAccountResource(a)) {
			return VideoSettingsResult{}, ErrAccountNotFound
		}
		if err := StandardAccountAccess(txctx, a); err != nil {
			return VideoSettingsResult{}, err
		}
		if err := StandardAccountGroupFilter(txctx, patch.GroupID, a.Platform, a.Type); err != nil {
			return VideoSettingsResult{}, err
		}
	}
	current, changed, err := applyVideoSettingsPatch(a, patch, s.cfg)
	if err != nil {
		return VideoSettingsResult{}, err
	}
	if changed {
		if err = repo.PatchVideoSettingsLocked(txctx, a); err != nil {
			return VideoSettingsResult{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return VideoSettingsResult{}, err
	}
	if changed {
		repo.ScopedAdminCommitted(ctx, a.ID, false)
	}
	costRevision := ""
	if patch.Target == "cost_override" {
		costRevision, _ = videoCostRevision(a, patch.BaseModel)
	}
	return VideoSettingsResult{ExpectedCostRevision: costRevision, AccountID: a.ID, UpdatedAt: a.UpdatedAt, CurrentSpec: current, ExpectedRevision: videoSettingsSource(a, s.cfg).ExpectedRevision}, nil
}
