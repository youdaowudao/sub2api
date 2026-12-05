package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shopspring/decimal"
)

const (
	VideoRelayEvidenceProfileKey    = "openai_video_billing_profile"
	VideoRelayEvidenceProjectionKey = "openai_video_billing_profile_projection"
	videoRelayEvidenceNewAPI        = "newapi_token_log_v1"
	videoRelayEvidenceFinal         = "completed_bill_final"
)

type VideoRelayEvidenceProfile struct {
	ID                           string              `json:"id"`
	ExpectedVersion              string              `json:"expected_version"`
	InitialReferenceSecondsFinal bool                `json:"initial_reference_seconds_final"`
	Finality                     string              `json:"finality"`
	Models                       map[string][]string `json:"models"`
	FixedNetModels               map[string][]string `json:"fixed_net_models,omitempty"`
	QuotaSource                  string              `json:"quota_source"`
	ExpectedQPU                  string              `json:"expected_qpu"`
	UnitFactor                   string              `json:"unit_factor"`
	ProofNote                    string              `json:"proof_note,omitempty"`
	VerifiedAt                   *time.Time          `json:"verified_at,omitempty"`
	VerifiedRouteFingerprint     string              `json:"verified_route_fingerprint,omitempty"`
	VerifiedConfigHash           string              `json:"verified_config_hash,omitempty"`
}

type VideoRelayEvidenceContract struct {
	ID                           string `json:"id"`
	ExpectedVersion              string `json:"expected_version"`
	InitialReferenceSecondsFinal bool   `json:"initial_reference_seconds_final"`
	Finality                     string `json:"finality"`
	QuotaSource                  string `json:"quota_source"`
	ExpectedQPU                  string `json:"expected_qpu"`
	UnitFactor                   string `json:"unit_factor"`
	Model                        string `json:"model"`
	Resolution                   string `json:"resolution"`
	FixedNetOnly                 bool   `json:"fixed_net_only,omitempty"`
	ContractHash                 string `json:"contract_hash"`
}

func (p VideoRelayEvidenceProfile) Contract(model, resolution string) VideoRelayEvidenceContract {
	c := VideoRelayEvidenceContract{ID: p.ID, ExpectedVersion: p.ExpectedVersion, InitialReferenceSecondsFinal: p.InitialReferenceSecondsFinal, Finality: p.Finality, QuotaSource: p.QuotaSource, ExpectedQPU: p.ExpectedQPU, UnitFactor: p.UnitFactor, Model: model, Resolution: resolution}
	raw, _ := json.Marshal(c)
	c.ContractHash = videoRelayFingerprint("video-evidence-contract-v1", string(raw))
	return c
}

func (p VideoRelayEvidenceProfile) fixedContract(model, resolution string) VideoRelayEvidenceContract {
	c := p.Contract(model, resolution)
	c.InitialReferenceSecondsFinal = false
	c.FixedNetOnly = true
	c.ContractHash = ""
	raw, _ := json.Marshal(c)
	c.ContractHash = videoRelayFingerprint("video-evidence-contract-v1", string(raw))
	return c
}

func validEvidenceASCII(v string, maxLen int) bool {
	return len(v) > 0 && len(v) <= maxLen && strings.TrimSpace(v) == v && strings.IndexFunc(v, func(r rune) bool { return r < 32 || r > 126 }) < 0
}

func (p VideoRelayEvidenceProfile) normalize() (VideoRelayEvidenceProfile, error) {
	if p.ID != videoRelayEvidenceNewAPI || p.Finality != videoRelayEvidenceFinal || !validEvidenceASCII(p.ExpectedVersion, 128) ||
		(p.QuotaSource != "fixed" && p.QuotaSource != "status") || len(p.Models)+len(p.FixedNetModels) == 0 || len(p.Models) > 500 || len(p.FixedNetModels) > 500 || utf8.RuneCountInString(p.ProofNote) > 256 {
		return p, errors.New("invalid video billing evidence contract")
	}
	n, err := strconv.ParseInt(p.ExpectedQPU, 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != p.ExpectedQPU {
		return p, errors.New("invalid expected quota per unit")
	}
	if len(p.UnitFactor) > 64 || strings.IndexFunc(p.UnitFactor, func(r rune) bool { return r != '.' && (r < '0' || r > '9') }) >= 0 {
		return p, errors.New("invalid billing unit factor")
	}
	unit, err := decimal.NewFromString(p.UnitFactor)
	if err != nil || !unit.IsPositive() {
		return p, errors.New("invalid billing unit factor")
	}
	p.UnitFactor = unit.String()
	models, err := normalizeVideoRelayEvidenceModels(p.Models)
	if err != nil {
		return p, err
	}
	fixed, err := normalizeVideoRelayEvidenceModels(p.FixedNetModels)
	if err != nil {
		return p, err
	}
	p.Models, p.FixedNetModels = models, fixed
	return p, nil
}

func normalizeVideoRelayEvidenceModels(input map[string][]string) (map[string][]string, error) {
	if len(input) == 0 {
		return nil, nil
	}
	models := make(map[string][]string, len(input))
	for model, res := range input {
		if model == "" || strings.TrimSpace(model) != model || utf8.RuneCountInString(model) > 100 || strings.ContainsAny(model, "*?\x00\r\n") || len(res) == 0 {
			return nil, errors.New("invalid evidence model")
		}
		normalized, err := NormalizeVideoRelayResolutions(res)
		if err != nil || len(normalized) != len(res) {
			return nil, errors.New("invalid evidence resolutions")
		}
		models[model] = normalized
	}
	return models, nil
}
func (c VideoRelayEvidenceContract) Valid(model, resolution string) bool {
	if c.Model != model || c.Resolution != resolution {
		return false
	}
	p, err := (VideoRelayEvidenceProfile{ID: c.ID, ExpectedVersion: c.ExpectedVersion, InitialReferenceSecondsFinal: c.InitialReferenceSecondsFinal, Finality: c.Finality, QuotaSource: c.QuotaSource, ExpectedQPU: c.ExpectedQPU, UnitFactor: c.UnitFactor, Models: map[string][]string{model: {resolution}}}).normalize()
	if err != nil {
		return false
	}
	if c.FixedNetOnly {
		return p.fixedContract(model, resolution) == c
	}
	return p.Contract(model, resolution) == c
}
func decodeVideoRelayEvidenceProfile(raw any) (VideoRelayEvidenceProfile, error) {
	var p VideoRelayEvidenceProfile
	b, err := json.Marshal(raw)
	if err != nil {
		return p, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err = d.Decode(&p); err != nil {
		return p, err
	}
	return p.normalize()
}

func (p VideoRelayEvidenceProfile) draft() VideoRelayEvidenceProfile {
	p.VerifiedAt = nil
	p.VerifiedRouteFingerprint = ""
	p.VerifiedConfigHash = ""
	return p
}
func profileMap(p VideoRelayEvidenceProfile) map[string]any {
	b, _ := json.Marshal(p)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// Drop server-managed proof when credentials cross an input/duplication
// boundary. Only the ordinary existing-account update can issue proof.
func stripVideoRelayEvidenceProof(creds map[string]any) {
	if creds == nil {
		return
	}
	if raw, ok := videoRelayObject(creds[VideoRelayEvidenceProfileKey]); ok {
		out := maps.Clone(raw)
		for _, k := range []string{"verified_at", "verified_route_fingerprint", "verified_config_hash", "contract_hash", "verified", "confirm_verified"} {
			delete(out, k)
		}
		creds[VideoRelayEvidenceProfileKey] = out
	}
}
func validateVideoRelayEvidenceDraft(creds map[string]any, platform, kind string) error {
	if _, present := creds[VideoRelayEvidenceProjectionKey]; present {
		return errors.New("internal video billing projection cannot be configured")
	}
	raw, present := creds[VideoRelayEvidenceProfileKey]
	if !present {
		return nil
	}
	if raw == nil {
		delete(creds, VideoRelayEvidenceProfileKey)
		return nil
	}
	if platform != PlatformOpenAI || kind != AccountTypeAPIKey {
		return errors.New("video billing evidence requires an OpenAI API key account")
	}
	stripVideoRelayEvidenceProof(creds)
	p, err := decodeVideoRelayEvidenceProfile(creds[VideoRelayEvidenceProfileKey])
	if err != nil {
		return err
	}
	creds[VideoRelayEvidenceProfileKey] = profileMap(p.draft())
	return nil
}

// Scope binding includes existing normalized output/material/status settings
// and route identity, not observational timing, name or pricing.
func videoRelayEvidenceBinding(a *Account, p VideoRelayEvidenceProfile) (string, string, error) {
	if a == nil || a.ID <= 0 || a.Platform != PlatformOpenAI || a.Type != AccountTypeAPIKey || !a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityVideos) {
		return "", "", errors.New("video billing account unavailable")
	}
	collection, err := canonicalVideoRelayCollectionURL(strings.TrimSpace(a.GetCredential("base_url")))
	bearer := strings.TrimSpace(a.GetOpenAIProtocolAPIKey())
	if err != nil || collection == nil || (collection.Scheme != "https" && collection.Scheme != "http") || bearer == "" || strings.ContainsAny(a.GetOpenAIProtocolAPIKey(), "\r\n") {
		return "", "", errors.New("video billing route unavailable")
	}
	_, _, route := videoRelayRouteFingerprints(a, collection, bearer)
	raw, ok := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey])
	if !ok {
		return "", "", errors.New("video billing settings unavailable")
	}
	keys := append(slices.Clone(videoRelayLocalSpecKeys), "reference_upstream_limits", "status_identity")
	root, err := normalizeVideoRelayRow(pickVideoRelaySettings(raw, nil, keys), nil, true)
	if err != nil {
		return "", "", err
	}
	if v, exists := raw["model_overrides"]; exists && v != nil {
		overrides, ok := videoRelayObject(v)
		if !ok {
			return "", "", errors.New("invalid evidence override")
		}
		rows := map[string]any{}
		for name, v := range overrides {
			row, ok := videoRelayObject(v)
			if !ok {
				return "", "", errors.New("invalid evidence override")
			}
			partial := pickVideoRelaySettings(row, nil, keys)
			if len(partial) == 0 {
				continue
			}
			normalized, err := normalizeVideoRelayRow(partial, root, true)
			if err != nil {
				return "", "", err
			}
			rows[name] = normalized
		}
		if len(rows) > 0 {
			root["model_overrides"] = rows
		}
	}
	capabilities, _ := a.openAIEndpointCapabilitySet()
	draft := p.draft()
	draft.ProofNote = ""
	rawKey, err := json.Marshal([]any{draft, a.ID, route, a.Platform, a.Type, a.GetModelMapping(), capabilities, root})
	if err != nil {
		return "", "", err
	}
	return route, videoRelayFingerprint("video-evidence-binding-v1", string(rawKey)), nil
}

func validateVideoRelayEvidenceScope(a *Account, p VideoRelayEvidenceProfile) error {
	bases := map[string]bool{}
	mapping := a.GetModelMapping()
	for _, target := range mapping {
		if base := strings.TrimSpace(target); base != "" {
			bases[base] = true
		}
	}
	if len(mapping) == 0 {
		// The default row may explicitly switch to a final model whose
		// own named override is different. Empty base selects defaults;
		// it can never itself match the nonempty verified model list.
		bases[""] = true
		for model := range p.Models {
			bases[model] = true
		}
		for model := range p.FixedNetModels {
			bases[model] = true
		}
		// Without a request mapping, an explicit base override may
		// select a different final upstream model by requested duration.
		root, _ := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey])
		overrides, _ := videoRelayObject(root["model_overrides"])
		for base := range overrides {
			if base != "" && strings.TrimSpace(base) == base {
				bases[base] = true
			}
		}
	}
	covered := map[string]map[string]bool{}
	fixedCovered := map[string]map[string]bool{}
	for base := range bases {
		settings, ok := a.VideoRelaySettingsForModel(base)
		if !ok {
			continue
		}
		_, capErr := videoRelayReferenceCap(1, settings.DefaultSeconds, effectiveVideoRelayUpstreamLimits(a, base))
		finals := map[string]bool{}
		for sec, final := range settings.ModelsBySeconds {
			n, e := strconv.Atoi(sec)
			if e == nil && settings.duration().Allows(n) {
				finals[final] = true
			}
		}
		if len(settings.AllowedSeconds) > 0 {
			for _, sec := range settings.AllowedSeconds {
				if VideoRelayModelForSeconds(base, settings.ModelsBySeconds, sec) == base {
					finals[base] = true
					break
				}
			}
		} else if int64(settings.MaxSeconds)-int64(settings.MinSeconds)+1 > int64(len(settings.ModelsBySeconds)) {
			finals[base] = true
		}
		for _, res := range settings.Resolutions {
			for model := range finals {
				if _, needed := p.FixedNetModels[model]; needed {
					if fixedCovered[model] == nil {
						fixedCovered[model] = map[string]bool{}
					}
					fixedCovered[model][res] = true
				}
				if _, needed := p.Models[model]; needed && capErr == nil && videoRelayReferenceConditionPossible(settings, res, true) {
					if covered[model] == nil {
						covered[model] = map[string]bool{}
					}
					covered[model][res] = true
				}
			}
		}
	}
	for model, resolutions := range p.Models {
		for _, res := range resolutions {
			if !covered[model][res] {
				return errors.New("evidence model or resolution has no confirmed reference billing scope")
			}
		}
	}
	for model, resolutions := range p.FixedNetModels {
		for _, res := range resolutions {
			if !fixedCovered[model][res] {
				return errors.New("fixed net evidence model or resolution is not served by this account")
			}
		}
	}
	return nil
}

func verifiedVideoRelayEvidenceProfile(a *Account) (VideoRelayEvidenceProfile, bool) {
	raw, present := a.Credentials[VideoRelayEvidenceProfileKey]
	if !present {
		return VideoRelayEvidenceProfile{}, false
	}
	p, err := decodeVideoRelayEvidenceProfile(raw)
	if err != nil || p.VerifiedAt == nil || p.VerifiedConfigHash == "" || p.VerifiedRouteFingerprint == "" {
		return p, false
	}
	route, hash, err := videoRelayEvidenceBinding(a, p)
	return p, err == nil && route == p.VerifiedRouteFingerprint && hash == p.VerifiedConfigHash
}

// Normal updates may preserve a previously issued binding, never an input
// proof. An explicit full-admin confirmation is required to issue a new one.
func applyVideoRelayEvidenceUpdate(a *Account, previous map[string]any, incoming map[string]any, allowConfirm bool, now time.Time) error {
	if _, present := incoming[VideoRelayEvidenceProjectionKey]; present {
		return errors.New("internal video billing projection cannot be configured")
	}
	input, present := incoming[VideoRelayEvidenceProfileKey]
	if !present {
		if v, ok := previous[VideoRelayEvidenceProfileKey]; ok {
			if a.Credentials == nil {
				a.Credentials = map[string]any{}
			}
			a.Credentials[VideoRelayEvidenceProfileKey] = v
			invalidateVideoRelayEvidenceProof(a)
		}
		return nil
	}
	if !allowConfirm {
		prior, priorOK := previous[VideoRelayEvidenceProfileKey]
		b, _ := json.Marshal(prior)
		c, _ := json.Marshal(input)
		if priorOK && bytes.Equal(b, c) {
			a.Credentials[VideoRelayEvidenceProfileKey] = prior
			invalidateVideoRelayEvidenceProof(a)
			return nil
		}
		return errors.New("video billing evidence requires full administrator access")
	}
	if input == nil {
		delete(a.Credentials, VideoRelayEvidenceProfileKey)
		return nil
	}
	confirm := false
	if raw, ok := videoRelayObject(input); ok {
		if v, found := raw["confirm_verified"]; found {
			b, valid := v.(bool)
			if !valid {
				return errors.New("invalid billing verification confirmation")
			}
			confirm = b
		}
	}
	if err := validateVideoRelayEvidenceDraft(a.Credentials, a.Platform, a.Type); err != nil {
		return err
	}
	raw, exists := a.Credentials[VideoRelayEvidenceProfileKey]
	if !exists {
		return nil
	}
	p, err := decodeVideoRelayEvidenceProfile(raw)
	if err != nil {
		return err
	}
	old, oldErr := decodeVideoRelayEvidenceProfile(previous[VideoRelayEvidenceProfileKey])
	if confirm {
		if err := validateVideoRelayEvidenceScope(a, p); err != nil {
			return err
		}
		if strings.TrimSpace(p.ProofNote) == "" {
			return errors.New("verification evidence note is required")
		}
		route, hash, err := videoRelayEvidenceBinding(a, p)
		if err != nil {
			return err
		}
		stamp := now.UTC()
		p.VerifiedAt = &stamp
		p.VerifiedRouteFingerprint = route
		p.VerifiedConfigHash = hash
	} else if oldErr == nil {
		oldValue, newValue := old.draft(), p.draft()
		oldValue.ProofNote = ""
		newValue.ProofNote = ""
		oldDraft, _ := json.Marshal(oldValue)
		newDraft, _ := json.Marshal(newValue)
		if bytes.Equal(oldDraft, newDraft) {
			p.VerifiedAt = old.VerifiedAt
			p.VerifiedRouteFingerprint = old.VerifiedRouteFingerprint
			p.VerifiedConfigHash = old.VerifiedConfigHash
		}
	}
	a.Credentials[VideoRelayEvidenceProfileKey] = profileMap(p)
	if !confirm {
		invalidateVideoRelayEvidenceProof(a)
	}
	return nil
}

// Existing mutations can invalidate, but never issue a verified binding.
func invalidateVideoRelayEvidenceProof(a *Account) {
	if a == nil {
		return
	}
	raw, ok := a.Credentials[VideoRelayEvidenceProfileKey]
	if !ok {
		return
	}
	p, e := decodeVideoRelayEvidenceProfile(raw)
	if e != nil {
		return
	}
	if p.VerifiedAt != nil {
		if _, valid := verifiedVideoRelayEvidenceProfile(a); !valid {
			a.Credentials[VideoRelayEvidenceProfileKey] = profileMap(p.draft())
		}
	}
}

type videoRelayEvidenceProjection struct {
	Version int                          `json:"version"`
	Models  map[string]map[string]string `json:"models"`
}

func VideoRelayEvidenceProjection(a *Account) any {
	if a == nil {
		return nil
	}
	p, ok := verifiedVideoRelayEvidenceProfile(a)
	if !ok || len(p.Models) == 0 {
		return nil
	}
	projection := videoRelayEvidenceProjection{Version: 1, Models: map[string]map[string]string{}}
	for model, rs := range p.Models {
		projection.Models[model] = map[string]string{}
		for _, r := range rs {
			projection.Models[model][r] = p.Contract(model, r).ContractHash
		}
	}
	return projection
}
func (a *Account) readVideoRelayEvidenceProjection() *videoRelayEvidenceProjection {
	if a == nil {
		return nil
	}
	if _, present := a.Credentials[VideoRelayEvidenceProfileKey]; present {
		value := VideoRelayEvidenceProjection(a)
		if v, ok := value.(videoRelayEvidenceProjection); ok {
			return &v
		}
		return nil
	}
	if root, ok := videoRelayObject(a.Credentials[OpenAIVideoRelayCredentialsKey]); ok {
		if _, present := root["cost_rules"]; present {
			return nil
		}
		if overrides, ok := videoRelayObject(root["model_overrides"]); ok {
			for _, value := range overrides {
				if row, ok := videoRelayObject(value); ok {
					if _, present := row["cost_rules"]; present {
						return nil
					}
				}
			}
		}
	}
	raw, err := json.Marshal(a.Credentials[VideoRelayEvidenceProjectionKey])
	var p videoRelayEvidenceProjection
	if err != nil || json.Unmarshal(raw, &p) != nil || p.Version != 1 || len(p.Models) > 500 {
		return nil
	}
	return &p
}
func (p *videoRelayEvidenceProjection) hash(model, res string) string {
	if p == nil {
		return ""
	}
	hash := p.Models[model][res]
	if len(hash) != 64 || strings.IndexFunc(hash, func(r rune) bool { return (r < '0' || r > '9') && (r < 'a' || r > 'f') }) >= 0 {
		return ""
	}
	return hash
}
func (a *Account) videoRelayEvidenceReady(model, res string, full bool) (*VideoRelayEvidenceContract, string, bool) {
	if a == nil {
		return nil, "", false
	}
	if _, present := a.Credentials[VideoRelayEvidenceProfileKey]; present {
		p, ok := verifiedVideoRelayEvidenceProfile(a)
		if !ok || !slices.Contains(p.Models[model], res) {
			return nil, "", false
		}
		c := p.Contract(model, res)
		return &c, c.ContractHash, true
	}
	if full {
		return nil, "", false
	}
	hash := a.readVideoRelayEvidenceProjection().hash(model, res)
	return nil, hash, hash != ""
}

// A fixed proof is frozen only at actual queue-send authorization, never
// inferred later from the current account or a dynamic-only contract.
func VideoRelayFixedAdmission(a *Account, task *VideoRelayTask) *VideoRelayEvidenceContract {
	if a == nil || task == nil || task.HasDynamicBilling() {
		return nil
	}
	p, ok := verifiedVideoRelayEvidenceProfile(a)
	if !ok || !slices.Contains(p.FixedNetModels[task.UpstreamModel], task.Resolution) {
		return nil
	}
	c := p.fixedContract(task.UpstreamModel, task.Resolution)
	return &c
}

// Safe administrator draft, no route/hash or credential material.
func VideoRelayEvidencePublic(a *Account) map[string]any {
	if a == nil {
		return nil
	}
	p, err := decodeVideoRelayEvidenceProfile(a.Credentials[VideoRelayEvidenceProfileKey])
	if err != nil {
		return nil
	}
	out := profileMap(p.draft())
	_, verified := verifiedVideoRelayEvidenceProfile(a)
	out["verified"] = verified
	if p.VerifiedAt != nil {
		out["verified_at"] = p.VerifiedAt
	}
	return out
}

func VideoRelayEvidenceExport(creds map[string]any) map[string]any {
	_, profile := creds[VideoRelayEvidenceProfileKey]
	_, projection := creds[VideoRelayEvidenceProjectionKey]
	if !profile && !projection {
		return creds
	}
	out := maps.Clone(creds)
	if out == nil {
		return nil
	}
	delete(out, VideoRelayEvidenceProjectionKey)
	if p, err := decodeVideoRelayEvidenceProfile(out[VideoRelayEvidenceProfileKey]); err == nil {
		out[VideoRelayEvidenceProfileKey] = profileMap(p.draft())
	} else {
		delete(out, VideoRelayEvidenceProfileKey)
	}
	return out
}
func VideoRelayCredentialsRequireProbe(creds map[string]any) bool {
	for k := range creds {
		if k != VideoRelayEvidenceProfileKey {
			return true
		}
	}
	return false
}
