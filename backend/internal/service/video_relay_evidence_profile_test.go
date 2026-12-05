//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"maps"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func fixtureVideoRelayEvidenceProfile(models map[string][]string) VideoRelayEvidenceProfile {
	return VideoRelayEvidenceProfile{ID: videoRelayEvidenceNewAPI, ExpectedVersion: "fixture-paid-v1", InitialReferenceSecondsFinal: true, Finality: videoRelayEvidenceFinal, Models: models, QuotaSource: "fixed", ExpectedQPU: "500000", UnitFactor: "1", ProofNote: "synthetic fixture, not production verification"}
}
func attachVideoRelayProfileFixture(t *testing.T, a *Account, models map[string][]string) {
	t.Helper()
	draft := fixtureVideoRelayEvidenceProfile(models)
	raw := profileMap(draft)
	raw["confirm_verified"] = true
	previous := maps.Clone(a.Credentials)
	a.Credentials[VideoRelayEvidenceProfileKey] = raw
	require.NoError(t, applyVideoRelayEvidenceUpdate(a, previous, map[string]any{VideoRelayEvidenceProfileKey: raw}, true, time.Unix(10, 0)))
}

func TestVideoRelayEvidenceProfileBindingAndSafeCopies(t *testing.T) {
	a := fixtureVideoRelayReferenceAccount(1, map[string]any{"reference_limits": map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}}, "reference_upstream_limits": map[string]any{"video_total_le_output": true}})
	require.Error(t, validateVideoRelayEvidenceScope(&a, fixtureVideoRelayEvidenceProfile(map[string][]string{"public": {"720p"}})))
	require.NoError(t, validateVideoRelayEvidenceScope(&a, fixtureVideoRelayEvidenceProfile(map[string][]string{"base-video": {"720p"}})))
	attachVideoRelayProfileFixture(t, &a, map[string][]string{"base-video": {"720p"}})
	p, ok := verifiedVideoRelayEvidenceProfile(&a)
	require.True(t, ok)
	contract, hash, ready := a.videoRelayEvidenceReady("base-video", "720p", true)
	require.True(t, ready)
	require.True(t, contract.Valid("base-video", "720p"))
	require.NotEmpty(t, hash)
	_, _, ready = a.videoRelayEvidenceReady("base-video", "1440p", true)
	require.False(t, ready)
	// Names, price and observational timing are not binding material.
	before := maps.Clone(a.Credentials)
	a.Name = "fixture rename"
	a.Concurrency = 7
	// The full APIKey edit form adds presentation-only mapping order to
	// legacy accounts. Actual mapping resolution is unchanged.
	a.Credentials["model_mapping_order"] = []string{"public"}
	raw := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	raw["cost_rules"] = []VideoRelayPriceRule{dynamicRule("720p", VideoRelayPricePerItem, 1, .17)}
	raw["timing_note"] = "fixture"
	require.NoError(t, applyVideoRelayEvidenceUpdate(&a, before, nil, true, time.Now()))
	p2, ok := verifiedVideoRelayEvidenceProfile(&a)
	require.True(t, ok)
	require.Equal(t, p.VerifiedConfigHash, p2.VerifiedConfigHash)
	public := VideoRelayEvidencePublic(&a)
	require.Equal(t, true, public["verified"])
	require.NotContains(t, public, "verified_config_hash")
	require.NotContains(t, public, "verified_route_fingerprint")
	draft := VideoRelayEvidenceExport(a.Credentials)
	require.NotContains(t, draft[VideoRelayEvidenceProfileKey], "verified_at")
	clone := a
	clone.ID = 2
	_, ok = verifiedVideoRelayEvidenceProfile(&clone)
	require.False(t, ok)
	clone.Credentials = maps.Clone(a.Credentials)
	require.NoError(t, validateVideoRelayEvidenceDraft(clone.Credentials, clone.Platform, clone.Type))
	require.Nil(t, VideoRelayEvidencePublic(&clone)["verified_at"])
	projected := a
	projected.Credentials = maps.Clone(a.Credentials)
	delete(projected.Credentials, VideoRelayEvidenceProfileKey)
	projected.Credentials[OpenAIVideoRelayCredentialsKey] = VideoRelaySchedulerProjection(raw)
	projected.Credentials[VideoRelayEvidenceProjectionKey] = VideoRelayEvidenceProjection(&a)
	_, projectedHash, ok := projected.videoRelayEvidenceReady("base-video", "720p", false)
	require.True(t, ok)
	require.Equal(t, hash, projectedHash)
	_, _, ok = projected.videoRelayEvidenceReady("base-video", "720p", true)
	require.False(t, ok)
	delete(projected.Credentials, VideoRelayEvidenceProjectionKey)
	_, _, ok = projected.videoRelayEvidenceReady("base-video", "720p", false)
	require.False(t, ok)

	// Ordinary full form round trip of redacted profile must keep original proof.
	incoming := maps.Clone(a.Credentials)
	incoming[VideoRelayEvidenceProfileKey] = public
	a.Credentials = maps.Clone(incoming)
	SanitizeStoredCredentials(a.Platform, a.Credentials)
	require.NoError(t, applyVideoRelayEvidenceUpdate(&a, before, incoming, true, time.Now()))
	p3, ok := verifiedVideoRelayEvidenceProfile(&a)
	require.True(t, ok)
	require.Equal(t, p.VerifiedAt, p3.VerifiedAt)

	previous := maps.Clone(a.Credentials)
	a.Credentials = maps.Clone(a.Credentials)
	a.Credentials["api_key"] = "different-fixture"
	require.NoError(t, applyVideoRelayEvidenceUpdate(&a, previous, map[string]any{"api_key": "different-fixture"}, true, time.Now()))
	_, ok = verifiedVideoRelayEvidenceProfile(&a)
	require.False(t, ok)
	a.Credentials["api_key"] = previous["api_key"]
	_, ok = verifiedVideoRelayEvidenceProfile(&a)
	require.False(t, ok, "invalidated binding must not reappear from a reverted key")
}
func TestVideoRelayEvidenceProfileInputRestrictions(t *testing.T) {
	a := fixtureVideoRelayReferenceAccount(1, nil)
	p := fixtureVideoRelayEvidenceProfile(map[string][]string{"base-video": {"720p"}})
	raw := profileMap(p)
	raw["verified_at"] = time.Now()
	raw["verified_config_hash"] = "forged"
	raw["verified_route_fingerprint"] = "forged"
	raw["confirm_verified"] = true
	a.Credentials[VideoRelayEvidenceProfileKey] = raw
	// Create/duplicate path sanitizes the input proof, confirmation is not inherited.
	require.NoError(t, validateVideoRelayEvidenceDraft(a.Credentials, a.Platform, a.Type))
	_, ok := verifiedVideoRelayEvidenceProfile(&a)
	require.False(t, ok)
	require.Error(t, applyVideoRelayEvidenceUpdate(&a, nil, map[string]any{VideoRelayEvidenceProfileKey: raw}, false, time.Now()))
	bad := maps.Clone(a.Credentials)
	bad[VideoRelayEvidenceProjectionKey] = map[string]any{"version": 1}
	require.Error(t, validateVideoRelayEvidenceDraft(bad, a.Platform, a.Type))
	require.False(t, VideoRelayCredentialsRequireProbe(map[string]any{VideoRelayEvidenceProfileKey: raw}))
	require.False(t, VideoRelayCredentialsRequireProbe(map[string]any{VideoRelayEvidenceProfileKey: nil}))
	require.True(t, VideoRelayCredentialsRequireProbe(map[string]any{VideoRelayEvidenceProfileKey: raw, "base_url": "https://fixture.test"}))
	for _, mutate := range []func(*VideoRelayEvidenceProfile){
		func(p *VideoRelayEvidenceProfile) { p.Finality = "unknown" },
		func(p *VideoRelayEvidenceProfile) { p.ExpectedQPU = "0" },
		func(p *VideoRelayEvidenceProfile) { p.UnitFactor = "0" },
		func(p *VideoRelayEvidenceProfile) { p.Models = map[string][]string{"*": {"720p"}} },
		func(p *VideoRelayEvidenceProfile) { p.ExpectedVersion = "" },
	} {
		bad := p
		mutate(&bad)
		_, err := bad.normalize()
		require.Error(t, err)
	}
	exported, _ := json.Marshal(VideoRelayEvidenceExport(a.Credentials))
	require.NotContains(t, string(exported), "verified_config_hash")
}

func TestVideoRelayEvidenceAdminProfileOnlyUpdate(t *testing.T) {
	a := fixtureVideoRelayReferenceAccount(99, map[string]any{"reference_limits": map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}}, "reference_upstream_limits": map[string]any{"video_total_le_output": true}})
	repo := &updateAccountCredsRepoStub{account: &a}
	svc := &adminServiceImpl{accountRepo: repo}
	original := maps.Clone(a.Credentials)
	raw := profileMap(fixtureVideoRelayEvidenceProfile(map[string][]string{"base-video": {"720p"}}))
	raw["confirm_verified"] = true
	updated, e := svc.UpdateAccount(context.Background(), a.ID, &UpdateAccountInput{OrdinaryVideoForm: true, Credentials: map[string]any{VideoRelayEvidenceProfileKey: raw}})
	require.NoError(t, e)
	require.Equal(t, 1, repo.updateCalls)
	require.Equal(t, original["base_url"], updated.Credentials["base_url"])
	require.Equal(t, original["model_mapping"], updated.Credentials["model_mapping"])
	_, ok := verifiedVideoRelayEvidenceProfile(updated)
	require.True(t, ok)
	// No server-managed proof in a newly constructed account or a copied draft.
	input := &CreateAccountInput{Name: "fixture", Platform: a.Platform, Type: a.Type, Credentials: maps.Clone(updated.Credentials)}
	created, e := buildAccountForCreate(input, map[string]any{})
	require.NoError(t, e)
	require.NotContains(t, created.Credentials[VideoRelayEvidenceProfileKey], "verified_config_hash")
	_, e = svc.BulkUpdateAccounts(context.Background(), &BulkUpdateAccountsInput{AccountIDs: []int64{a.ID}, Credentials: map[string]any{VideoRelayEvidenceProfileKey: raw}})
	require.Error(t, e)
	// Restricted full-account response cannot expose the new private sibling.
	scoped := adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{})
	require.NotContains(t, StandardAccountResponse(scoped, updated).Credentials, VideoRelayEvidenceProfileKey)
}

func TestVideoRelayEvidenceQueueAndSettingsProofRevocation(t *testing.T) {
	a := fixtureVideoRelayReferenceAccount(13, map[string]any{"reference_limits": map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}}, "reference_upstream_limits": map[string]any{"video_total_le_output": true}})
	attachVideoRelayProfileFixture(t, &a, map[string][]string{"base-video": {"720p"}})
	c, _, ok := a.videoRelayEvidenceReady("base-video", "720p", true)
	require.True(t, ok)
	snap := &VideoRelayBillingSnapshot{EvidenceProfile: c}
	require.True(t, videoRelayQueuedEvidenceReady(&a, snap, "base-video", "720p"))
	// Existing restricted capability edit and the dedicated video settings
	// writer revoke proof, including when configuration is restored later.
	previous := maps.Clone(a.Credentials)
	a.Credentials = maps.Clone(a.Credentials)
	a.Credentials["model_mapping"] = map[string]any{"public": "other-video"}
	require.NoError(t, applyVideoRelayEvidenceUpdate(&a, previous, map[string]any{"model_mapping": a.Credentials["model_mapping"]}, false, time.Now()))
	require.False(t, videoRelayQueuedEvidenceReady(&a, snap, "base-video", "720p"))
	a.Credentials["model_mapping"] = previous["model_mapping"]
	require.False(t, videoRelayQueuedEvidenceReady(&a, snap, "base-video", "720p"))
	attachVideoRelayProfileFixture(t, &a, map[string][]string{"base-video": {"720p"}})
	require.True(t, videoRelayQueuedEvidenceReady(&a, snap, "base-video", "720p"))
	a.Groups = []*Group{{ID: 10, Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeStandard}}
	src := videoSettingsSource(&a, nil)
	spec := pickVideoRelaySettings(a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any), nil, videoSettingsKeys())
	spec["min_seconds"], spec["default_seconds"] = 6, 6
	_, changed, e := applyVideoSettingsPatch(&a, VideoSettingsPatch{GroupID: 10, Target: "defaults", ExpectedRevision: src.ExpectedRevision, Spec: spec}, nil)
	require.NoError(t, e)
	require.True(t, changed)
	require.False(t, videoRelayQueuedEvidenceReady(&a, snap, "base-video", "720p"))
	require.NotContains(t, a.Credentials[VideoRelayEvidenceProfileKey], "verified_config_hash")
}

func TestVideoRelayEvidenceScopeUnmappedDurationOverride(t *testing.T) {
	a := fullRelayAccount(15)
	delete(a.Credentials, "model_mapping")
	a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{
		"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5,
		"model_overrides": map[string]any{"base-x": map[string]any{
			"resolutions": []string{"720p"}, "models_by_seconds": map[string]any{"5": "provider-x"},
			"reference_limits":          map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}},
			"reference_upstream_limits": map[string]any{"video_total_le_output": true},
		}},
	}
	require.NoError(t, validateVideoRelayEvidenceScope(&a, fixtureVideoRelayEvidenceProfile(map[string][]string{"provider-x": {"720p"}})))
	require.Error(t, validateVideoRelayEvidenceScope(&a, fixtureVideoRelayEvidenceProfile(map[string][]string{"unrelated": {"720p"}})))
	require.Error(t, validateVideoRelayEvidenceScope(&a, fixtureVideoRelayEvidenceProfile(map[string][]string{"base-x": {"720p"}})))
}

func TestVideoRelayEvidenceScopeUnmappedDefaultDurationOverride(t *testing.T) {
	a := fullRelayAccount(16)
	delete(a.Credentials, "model_mapping")
	a.Credentials[OpenAIVideoRelayCredentialsKey] = map[string]any{
		"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5,
		"models_by_seconds":         map[string]any{"5": "provider-x"},
		"reference_limits":          map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"720p"}},
		"reference_upstream_limits": map[string]any{"video_total_le_output": true},
		"model_overrides": map[string]any{"provider-x": map[string]any{
			"resolutions":      []string{"480p"},
			"reference_limits": map[string]any{"max_videos": 1, "max_total": 1, "reference_resolutions": []string{"480p"}},
		}},
	}
	settings, ok := a.VideoRelaySettingsForModel("another-base")
	require.True(t, ok)
	require.Equal(t, "provider-x", VideoRelayModelForSeconds("another-base", settings.ModelsBySeconds, 5))
	require.True(t, videoRelayReferenceConditionPossible(settings, "720p", true))
	require.NoError(t, validateVideoRelayEvidenceScope(&a, fixtureVideoRelayEvidenceProfile(map[string][]string{"provider-x": {"720p"}})))
	require.Error(t, validateVideoRelayEvidenceScope(&a, fixtureVideoRelayEvidenceProfile(map[string][]string{"unrelated": {"720p"}})))
}
