package product

import (
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/entql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/predicate"
	entprivacy "github.com/PlaybookMediaLLC/screenshot-studio/services/ent/privacy"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
)

// DateRange represents an optional closed time interval [Start, End].
// Boundaries are normalized to UTC when converted into Ent predicates.
type DateRange struct {
	Start *time.Time
	End   *time.Time
}

// Validate checks that Start is not after End when both bounds are provided.
func (r DateRange) Validate() error {
	if r.Start != nil && r.End != nil && r.Start.UTC().After(r.End.UTC()) {
		return invalid("start time must be on or before end time")
	}
	return nil
}

// IsEmpty reports whether neither bound is set.
func (r DateRange) IsEmpty() bool {
	return r.Start == nil && r.End == nil
}

// NormalizeSearchTerm trims whitespace, collapses internal whitespace runs, and
// strips NUL bytes. It returns the normalized term and whether it is non-empty.
func NormalizeSearchTerm(raw string) (string, bool) {
	cleaned := strings.ReplaceAll(raw, "\x00", "")
	trimmed := strings.TrimSpace(cleaned)
	if trimmed == "" {
		return "", false
	}
	return strings.Join(strings.Fields(trimmed), " "), true
}

// --- AuditLog composable predicates ---

// AuditLogInOrg scopes AuditLog queries to organizationID.
func AuditLogInOrg(organizationID string) predicate.AuditLog {
	return auditlog.OrganizationID(organizationID)
}

// AuditLogCreatedBetween builds an inclusive [Start, End] predicate on created_at.
func AuditLogCreatedBetween(r DateRange) (predicate.AuditLog, bool, error) {
	if err := r.Validate(); err != nil {
		return nil, false, err
	}
	var preds []predicate.AuditLog
	if r.Start != nil {
		preds = append(preds, auditlog.CreatedAtGTE(r.Start.UTC()))
	}
	if r.End != nil {
		preds = append(preds, auditlog.CreatedAtLTE(r.End.UTC()))
	}
	return combineAuditLogPredicates(preds)
}

// AuditLogSearch builds a case-insensitive substring predicate against the
// trigram-indexed search_text column when term is non-empty.
func AuditLogSearch(term string) (predicate.AuditLog, bool) {
	normalized, ok := NormalizeSearchTerm(term)
	if !ok {
		return nil, false
	}
	return auditlog.SearchTextContainsFold(normalized), true
}

// AuditLogOutcomes matches any of the supplied audit outcomes.
func AuditLogOutcomes(outcomes ...auditlog.Outcome) (predicate.AuditLog, bool) {
	if len(outcomes) == 0 {
		return nil, false
	}
	if len(outcomes) == 1 {
		return auditlog.OutcomeEQ(outcomes[0]), true
	}
	return auditlog.OutcomeIn(outcomes...), true
}

// AuditLogSucceeded matches AuditLog entries with outcome = SUCCEEDED.
func AuditLogSucceeded() predicate.AuditLog {
	return auditlog.OutcomeEQ(auditlog.OutcomeSUCCEEDED)
}

// AuditLogNotSucceeded matches AuditLog entries whose outcome is not SUCCEEDED.
func AuditLogNotSucceeded() predicate.AuditLog {
	return auditlog.Not(auditlog.OutcomeEQ(auditlog.OutcomeSUCCEEDED))
}

func combineAuditLogPredicates(preds []predicate.AuditLog) (predicate.AuditLog, bool, error) {
	switch len(preds) {
	case 0:
		return nil, false, nil
	case 1:
		return preds[0], true, nil
	default:
		return auditlog.And(preds...), true, nil
	}
}

// --- Campaign composable predicates ---

// CampaignInOrg scopes Campaign queries to organizationID.
func CampaignInOrg(organizationID string) predicate.Campaign {
	return campaign.OrganizationID(organizationID)
}

// CampaignActive excludes ARCHIVED campaigns using campaign.Not.
func CampaignActive() predicate.Campaign {
	return campaign.Not(campaign.StatusEQ(campaign.StatusARCHIVED))
}

// CampaignStatuses matches any of the supplied campaign statuses.
func CampaignStatuses(statuses ...campaign.Status) (predicate.Campaign, bool) {
	if len(statuses) == 0 {
		return nil, false
	}
	if len(statuses) == 1 {
		return campaign.StatusEQ(statuses[0]), true
	}
	return campaign.StatusIn(statuses...), true
}

// CampaignCreatedBetween builds an inclusive [Start, End] predicate on created_at.
func CampaignCreatedBetween(r DateRange) (predicate.Campaign, bool, error) {
	if err := r.Validate(); err != nil {
		return nil, false, err
	}
	var preds []predicate.Campaign
	if r.Start != nil {
		preds = append(preds, campaign.CreatedAtGTE(r.Start.UTC()))
	}
	if r.End != nil {
		preds = append(preds, campaign.CreatedAtLTE(r.End.UTC()))
	}
	return combineCampaignPredicates(preds)
}

// CampaignSearch matches normalized non-empty search text against campaign name
// or objective via campaign.Or.
func CampaignSearch(term string) (predicate.Campaign, bool) {
	normalized, ok := NormalizeSearchTerm(term)
	if !ok {
		return nil, false
	}
	return campaign.Or(
		campaign.NameContainsFold(normalized),
		campaign.ObjectiveContainsFold(normalized),
	), true
}

func combineCampaignPredicates(preds []predicate.Campaign) (predicate.Campaign, bool, error) {
	switch len(preds) {
	case 0:
		return nil, false, nil
	case 1:
		return preds[0], true, nil
	default:
		return campaign.And(preds...), true, nil
	}
}

// --- ContentDraft composable predicates ---

// ContentDraftInOrg scopes ContentDraft queries to organizationID.
func ContentDraftInOrg(organizationID string) predicate.ContentDraft {
	return contentdraft.OrganizationID(organizationID)
}

// ContentDraftActive excludes archived content drafts using contentdraft.Not.
func ContentDraftActive() predicate.ContentDraft {
	return contentdraft.Not(contentdraft.StatusEQ(contentdraft.StatusArchived))
}

// ContentDraftStatuses matches any of the supplied draft statuses.
func ContentDraftStatuses(statuses ...contentdraft.Status) (predicate.ContentDraft, bool) {
	if len(statuses) == 0 {
		return nil, false
	}
	if len(statuses) == 1 {
		return contentdraft.StatusEQ(statuses[0]), true
	}
	return contentdraft.StatusIn(statuses...), true
}

// ContentDraftUpdatedBetween builds an inclusive [Start, End] predicate on updated_at.
func ContentDraftUpdatedBetween(r DateRange) (predicate.ContentDraft, bool, error) {
	if err := r.Validate(); err != nil {
		return nil, false, err
	}
	var preds []predicate.ContentDraft
	if r.Start != nil {
		preds = append(preds, contentdraft.UpdatedAtGTE(r.Start.UTC()))
	}
	if r.End != nil {
		preds = append(preds, contentdraft.UpdatedAtLTE(r.End.UTC()))
	}
	return combineContentDraftPredicates(preds)
}

// ContentDraftPlannedBetween builds an inclusive [Start, End] predicate on planned_for.
func ContentDraftPlannedBetween(r DateRange) (predicate.ContentDraft, bool, error) {
	if err := r.Validate(); err != nil {
		return nil, false, err
	}
	var preds []predicate.ContentDraft
	if r.Start != nil {
		preds = append(preds, contentdraft.PlannedForGTE(r.Start.UTC()))
	}
	if r.End != nil {
		preds = append(preds, contentdraft.PlannedForLTE(r.End.UTC()))
	}
	return combineContentDraftPredicates(preds)
}

// ContentDraftSearch matches normalized non-empty search text against the
// trigram-indexed title or plain_text columns via contentdraft.Or.
func ContentDraftSearch(term string) (predicate.ContentDraft, bool) {
	normalized, ok := NormalizeSearchTerm(term)
	if !ok {
		return nil, false
	}
	return contentdraft.Or(
		contentdraft.TitleContainsFold(normalized),
		contentdraft.PlainTextContainsFold(normalized),
	), true
}

func combineContentDraftPredicates(preds []predicate.ContentDraft) (predicate.ContentDraft, bool, error) {
	switch len(preds) {
	case 0:
		return nil, false, nil
	case 1:
		return preds[0], true, nil
	default:
		return contentdraft.And(preds...), true, nil
	}
}

// --- Release composable predicates ---

// ReleaseInOrg scopes Release queries to organizationID.
func ReleaseInOrg(organizationID string) predicate.Release {
	return release.OrganizationID(organizationID)
}

// ReleaseActive excludes ARCHIVED and CANCELLED releases using release.Not.
func ReleaseActive() predicate.Release {
	return release.Not(release.StatusIn(release.StatusARCHIVED, release.StatusCANCELLED))
}

// ReleaseStatuses matches any of the supplied release statuses.
func ReleaseStatuses(statuses ...release.Status) (predicate.Release, bool) {
	if len(statuses) == 0 {
		return nil, false
	}
	if len(statuses) == 1 {
		return release.StatusEQ(statuses[0]), true
	}
	return release.StatusIn(statuses...), true
}

// ReleaseCreatedBetween builds an inclusive [Start, End] predicate on created_at.
func ReleaseCreatedBetween(r DateRange) (predicate.Release, bool, error) {
	if err := r.Validate(); err != nil {
		return nil, false, err
	}
	var preds []predicate.Release
	if r.Start != nil {
		preds = append(preds, release.CreatedAtGTE(r.Start.UTC()))
	}
	if r.End != nil {
		preds = append(preds, release.CreatedAtLTE(r.End.UTC()))
	}
	return combineReleasePredicates(preds)
}

// ReleaseUpdatedBetween builds an inclusive [Start, End] predicate on updated_at.
func ReleaseUpdatedBetween(r DateRange) (predicate.Release, bool, error) {
	if err := r.Validate(); err != nil {
		return nil, false, err
	}
	var preds []predicate.Release
	if r.Start != nil {
		preds = append(preds, release.UpdatedAtGTE(r.Start.UTC()))
	}
	if r.End != nil {
		preds = append(preds, release.UpdatedAtLTE(r.End.UTC()))
	}
	return combineReleasePredicates(preds)
}

// ReleaseSearch matches normalized non-empty search text against the
// trigram-indexed title or benefit_statement columns via release.Or.
func ReleaseSearch(term string) (predicate.Release, bool) {
	normalized, ok := NormalizeSearchTerm(term)
	if !ok {
		return nil, false
	}
	return release.Or(
		release.TitleContainsFold(normalized),
		release.BenefitStatementContainsFold(normalized),
	), true
}

func combineReleasePredicates(preds []predicate.Release) (predicate.Release, bool, error) {
	switch len(preds) {
	case 0:
		return nil, false, nil
	case 1:
		return preds[0], true, nil
	default:
		return release.And(preds...), true, nil
	}
}

// --- Field-allowlisted EntQL filter compiler ---

// FilterEntity identifies a supported Ent entity for dynamic EntQL filtering.
type FilterEntity string

const (
	FilterEntityAuditLog     FilterEntity = "audit_log"
	FilterEntityCampaign     FilterEntity = "campaign"
	FilterEntityContentDraft FilterEntity = "content_draft"
	FilterEntityRelease      FilterEntity = "release"
)

// FilterOp identifies a supported comparison operator in a FilterRule.
type FilterOp string

const (
	FilterOpEQ           FilterOp = "eq"
	FilterOpNEQ          FilterOp = "neq"
	FilterOpIn           FilterOp = "in"
	FilterOpNotIn        FilterOp = "not_in"
	FilterOpGT           FilterOp = "gt"
	FilterOpGTE          FilterOp = "gte"
	FilterOpLT           FilterOp = "lt"
	FilterOpLTE          FilterOp = "lte"
	FilterOpContainsFold FilterOp = "contains_fold"
	FilterOpHasPrefix    FilterOp = "has_prefix"
	FilterOpIsNull       FilterOp = "is_null"
	FilterOpNotNull      FilterOp = "not_null"
)

const (
	// MaxFilterRules caps the number of rules accepted in one FilterSpec to
	// prevent pathological query plans.
	MaxFilterRules = 20
	// MaxFilterInValues caps the number of elements in a single IN / NOT IN list.
	MaxFilterInValues = 100
)

// FilterRule describes a single structured filter condition against an
// allowlisted, indexed, non-sensitive column.
type FilterRule struct {
	Field  string
	Op     FilterOp
	Value  any
	Values []any
}

// FilterSpec groups structured filter rules for a specific entity.
// Rules are combined with AND by default; set MatchAny to true to combine with OR.
type FilterSpec struct {
	Entity   FilterEntity
	Rules    []FilterRule
	MatchAny bool
}

type filterFieldKind uint8

const (
	filterKindString filterFieldKind = iota + 1
	filterKindTime
	filterKindEnum
)

type allowlistedField struct {
	column     string
	kind       filterFieldKind
	nullable   bool
	ops        map[FilterOp]struct{}
	enumValues map[string]struct{}
}

func opSet(ops ...FilterOp) map[FilterOp]struct{} {
	m := make(map[FilterOp]struct{}, len(ops))
	for _, op := range ops {
		m[op] = struct{}{}
	}
	return m
}

func enumSet(vals ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(vals))
	for _, v := range vals {
		m[v] = struct{}{}
	}
	return m
}

var (
	opsExactString = opSet(FilterOpEQ, FilterOpNEQ, FilterOpIn, FilterOpNotIn)
	opsNullString  = opSet(FilterOpEQ, FilterOpNEQ, FilterOpIn, FilterOpNotIn, FilterOpIsNull, FilterOpNotNull)
	opsActionStr   = opSet(FilterOpEQ, FilterOpNEQ, FilterOpIn, FilterOpNotIn, FilterOpHasPrefix)
	opsTrgmSearch  = opSet(FilterOpContainsFold)
	opsTime        = opSet(FilterOpEQ, FilterOpGT, FilterOpGTE, FilterOpLT, FilterOpLTE)
	opsNullTime    = opSet(FilterOpEQ, FilterOpGT, FilterOpGTE, FilterOpLT, FilterOpLTE, FilterOpIsNull, FilterOpNotNull)
	opsEnum        = opSet(FilterOpEQ, FilterOpNEQ, FilterOpIn, FilterOpNotIn)
)

// entityFieldAllowlist maps every supported FilterEntity to ONLY its indexed,
// non-sensitive SQL columns. Tenant-scoping columns (organizationId), bearer
// tokens (shareToken), replay keys (idempotencyKey), hashes (ipHash),
// unindexed JSONB/blob fields (metadata, body, discussions, collabState), and
// internal scratch fields (scratchpad) are intentionally absent and fail closed
// with ErrInvalidInput.
var entityFieldAllowlist = map[FilterEntity]map[string]allowlistedField{
	FilterEntityAuditLog: {
		"id":            {column: auditlog.FieldID, kind: filterKindString, ops: opsExactString},
		"created_at":    {column: auditlog.FieldCreatedAt, kind: filterKindTime, ops: opsTime},
		"createdAt":     {column: auditlog.FieldCreatedAt, kind: filterKindTime, ops: opsTime},
		"action":        {column: auditlog.FieldAction, kind: filterKindString, ops: opsActionStr},
		"actor_user_id": {column: auditlog.FieldActorUserID, kind: filterKindString, nullable: true, ops: opsNullString},
		"actorUserId":   {column: auditlog.FieldActorUserID, kind: filterKindString, nullable: true, ops: opsNullString},
		"entity_type":   {column: auditlog.FieldEntityType, kind: filterKindString, ops: opsExactString},
		"entityType":    {column: auditlog.FieldEntityType, kind: filterKindString, ops: opsExactString},
		"entity_id":     {column: auditlog.FieldEntityID, kind: filterKindString, nullable: true, ops: opsNullString},
		"entityId":      {column: auditlog.FieldEntityID, kind: filterKindString, nullable: true, ops: opsNullString},
		"search_text":   {column: auditlog.FieldSearchText, kind: filterKindString, ops: opsTrgmSearch},
		"searchText":    {column: auditlog.FieldSearchText, kind: filterKindString, ops: opsTrgmSearch},
	},
	FilterEntityCampaign: {
		"id":                 {column: campaign.FieldID, kind: filterKindString, ops: opsExactString},
		"created_at":         {column: campaign.FieldCreatedAt, kind: filterKindTime, ops: opsTime},
		"createdAt":          {column: campaign.FieldCreatedAt, kind: filterKindTime, ops: opsTime},
		"updated_at":         {column: campaign.FieldUpdatedAt, kind: filterKindTime, ops: opsTime},
		"updatedAt":          {column: campaign.FieldUpdatedAt, kind: filterKindTime, ops: opsTime},
		"release_id":         {column: campaign.FieldReleaseID, kind: filterKindString, nullable: true, ops: opsNullString},
		"releaseId":          {column: campaign.FieldReleaseID, kind: filterKindString, nullable: true, ops: opsNullString},
		"product_surface_id": {column: campaign.FieldProductSurfaceID, kind: filterKindString, nullable: true, ops: opsNullString},
		"productSurfaceId":   {column: campaign.FieldProductSurfaceID, kind: filterKindString, nullable: true, ops: opsNullString},
		"name":               {column: campaign.FieldName, kind: filterKindString, ops: opsTrgmSearch},
	},
	FilterEntityContentDraft: {
		"id":              {column: contentdraft.FieldID, kind: filterKindString, ops: opsExactString},
		"created_at":      {column: contentdraft.FieldCreatedAt, kind: filterKindTime, ops: opsTime},
		"createdAt":       {column: contentdraft.FieldCreatedAt, kind: filterKindTime, ops: opsTime},
		"updated_at":      {column: contentdraft.FieldUpdatedAt, kind: filterKindTime, ops: opsTime},
		"updatedAt":       {column: contentdraft.FieldUpdatedAt, kind: filterKindTime, ops: opsTime},
		"social_set_id":   {column: contentdraft.FieldSocialSetID, kind: filterKindString, nullable: true, ops: opsNullString},
		"socialSetId":     {column: contentdraft.FieldSocialSetID, kind: filterKindString, nullable: true, ops: opsNullString},
		"campaign_id":     {column: contentdraft.FieldCampaignID, kind: filterKindString, nullable: true, ops: opsNullString},
		"campaignId":      {column: contentdraft.FieldCampaignID, kind: filterKindString, nullable: true, ops: opsNullString},
		"release_id":      {column: contentdraft.FieldReleaseID, kind: filterKindString, nullable: true, ops: opsNullString},
		"releaseId":       {column: contentdraft.FieldReleaseID, kind: filterKindString, nullable: true, ops: opsNullString},
		"source_draft_id": {column: contentdraft.FieldSourceDraftID, kind: filterKindString, nullable: true, ops: opsNullString},
		"sourceDraftId":   {column: contentdraft.FieldSourceDraftID, kind: filterKindString, nullable: true, ops: opsNullString},
		"planned_for":     {column: contentdraft.FieldPlannedFor, kind: filterKindTime, nullable: true, ops: opsNullTime},
		"plannedFor":      {column: contentdraft.FieldPlannedFor, kind: filterKindTime, nullable: true, ops: opsNullTime},
		"pinned_at":       {column: contentdraft.FieldPinnedAt, kind: filterKindTime, nullable: true, ops: opsNullTime},
		"pinnedAt":        {column: contentdraft.FieldPinnedAt, kind: filterKindTime, nullable: true, ops: opsNullTime},
		"title":           {column: contentdraft.FieldTitle, kind: filterKindString, ops: opsTrgmSearch},
		"plain_text":      {column: contentdraft.FieldPlainText, kind: filterKindString, ops: opsTrgmSearch},
		"plainText":       {column: contentdraft.FieldPlainText, kind: filterKindString, ops: opsTrgmSearch},
	},
	FilterEntityRelease: {
		"id":                 {column: release.FieldID, kind: filterKindString, ops: opsExactString},
		"status":             {column: release.FieldStatus, kind: filterKindEnum, ops: opsEnum, enumValues: enumSet(string(release.StatusDRAFT), string(release.StatusREADY), string(release.StatusARCHIVED), string(release.StatusCANCELLED))},
		"created_at":         {column: release.FieldCreatedAt, kind: filterKindTime, ops: opsTime},
		"createdAt":          {column: release.FieldCreatedAt, kind: filterKindTime, ops: opsTime},
		"updated_at":         {column: release.FieldUpdatedAt, kind: filterKindTime, ops: opsTime},
		"updatedAt":          {column: release.FieldUpdatedAt, kind: filterKindTime, ops: opsTime},
		"product_surface_id": {column: release.FieldProductSurfaceID, kind: filterKindString, nullable: true, ops: opsNullString},
		"productSurfaceId":   {column: release.FieldProductSurfaceID, kind: filterKindString, nullable: true, ops: opsNullString},
		"title":              {column: release.FieldTitle, kind: filterKindString, ops: opsTrgmSearch},
	},
}

// CompileEntQL validates rules against the strict indexed, non-sensitive field
// allowlist for entity and compiles them into a conjunction (AND) of entql.P
// predicates. Returns (nil, nil) when rules is empty, and wraps ErrInvalidInput
// for any unsupported entity, disallowed/unindexed/sensitive field, invalid
// operator, or malformed value.
func CompileEntQL(entity FilterEntity, rules []FilterRule) (entql.P, error) {
	return CompileFilterSpec(FilterSpec{
		Entity: entity,
		Rules:  rules,
	})
}

// CompileFilterSpec compiles a FilterSpec into a validated entql.P predicate.
// Returns (nil, nil) when spec.Rules is empty (after validating spec.Entity).
func CompileFilterSpec(spec FilterSpec) (entql.P, error) {
	fields, ok := entityFieldAllowlist[spec.Entity]
	if !ok {
		return nil, invalid(fmt.Sprintf("unsupported filter entity %q", spec.Entity))
	}
	if len(spec.Rules) == 0 {
		return nil, nil
	}
	if len(spec.Rules) > MaxFilterRules {
		return nil, invalid(fmt.Sprintf("too many filter rules: %d exceeds max %d", len(spec.Rules), MaxFilterRules))
	}

	compiled := make([]entql.P, 0, len(spec.Rules))
	for i, rule := range spec.Rules {
		p, err := compileFilterRule(spec.Entity, fields, rule)
		if err != nil {
			return nil, invalid(fmt.Sprintf("filter rule[%d]: %s", i, err.Error()))
		}
		compiled = append(compiled, p)
	}

	if len(compiled) == 1 {
		return compiled[0], nil
	}
	if spec.MatchAny {
		return entql.Or(compiled[0], compiled[1], compiled[2:]...), nil
	}
	return entql.And(compiled[0], compiled[1], compiled[2:]...), nil
}

// ApplyEntQLFilter compiles rules for entity and applies the resulting entql.P
// predicate directly to an Ent query/mutation filter (such as query.Filter()).
func ApplyEntQLFilter(filter entprivacy.Filter, entity FilterEntity, rules []FilterRule) error {
	return ApplyFilterSpec(filter, FilterSpec{
		Entity: entity,
		Rules:  rules,
	})
}

// ApplyFilterSpec compiles spec and applies it to filter when non-empty.
func ApplyFilterSpec(filter entprivacy.Filter, spec FilterSpec) error {
	if filter == nil {
		return invalid("ent filter is required")
	}
	pred, err := CompileFilterSpec(spec)
	if err != nil {
		return err
	}
	if pred != nil {
		filter.Where(pred)
	}
	return nil
}

func compileFilterRule(entity FilterEntity, fields map[string]allowlistedField, rule FilterRule) (entql.P, error) {
	fieldName := strings.TrimSpace(rule.Field)
	if fieldName == "" || strings.ContainsRune(fieldName, '\x00') {
		return nil, invalid("filter field is required")
	}
	spec, ok := fields[fieldName]
	if !ok {
		return nil, invalid(fmt.Sprintf("field %q is not filterable on %s", fieldName, entity))
	}
	if _, ok := spec.ops[rule.Op]; !ok {
		return nil, invalid(fmt.Sprintf("operator %q is not allowed on %s.%s", rule.Op, entity, fieldName))
	}

	switch rule.Op {
	case FilterOpIsNull:
		if !spec.nullable {
			return nil, invalid(fmt.Sprintf("field %s.%s is not nullable", entity, fieldName))
		}
		return entql.FieldNil(spec.column), nil
	case FilterOpNotNull:
		if !spec.nullable {
			return nil, invalid(fmt.Sprintf("field %s.%s is not nullable", entity, fieldName))
		}
		return entql.FieldNotNil(spec.column), nil
	case FilterOpIn, FilterOpNotIn:
		vals, err := coerceFilterSlice(spec, rule)
		if err != nil {
			return nil, err
		}
		if rule.Op == FilterOpIn {
			return entql.FieldIn(spec.column, vals...), nil
		}
		return entql.FieldNotIn(spec.column, vals...), nil
	case FilterOpContainsFold:
		raw, err := coerceStringValue(rule.Value, true)
		if err != nil {
			return nil, err
		}
		normalized, ok := NormalizeSearchTerm(raw)
		if !ok {
			return nil, invalid("search filter value must not be empty")
		}
		return entql.FieldContainsFold(spec.column, normalized), nil
	case FilterOpHasPrefix:
		raw, err := coerceStringValue(rule.Value, true)
		if err != nil {
			return nil, err
		}
		return entql.FieldHasPrefix(spec.column, raw), nil
	case FilterOpEQ, FilterOpNEQ, FilterOpGT, FilterOpGTE, FilterOpLT, FilterOpLTE:
		val, err := coerceScalarValue(spec, rule.Value)
		if err != nil {
			return nil, err
		}
		switch rule.Op {
		case FilterOpEQ:
			return entql.FieldEQ(spec.column, val), nil
		case FilterOpNEQ:
			return entql.FieldNEQ(spec.column, val), nil
		case FilterOpGT:
			return entql.FieldGT(spec.column, val), nil
		case FilterOpGTE:
			return entql.FieldGTE(spec.column, val), nil
		case FilterOpLT:
			return entql.FieldLT(spec.column, val), nil
		case FilterOpLTE:
			return entql.FieldLTE(spec.column, val), nil
		default:
			return nil, invalid(fmt.Sprintf("unsupported filter operator %q", rule.Op))
		}
	}
	return nil, invalid(fmt.Sprintf("unsupported filter operator %q", rule.Op))
}

func coerceFilterSlice(spec allowlistedField, rule FilterRule) ([]any, error) {
	rawVals := rule.Values
	if len(rawVals) == 0 && rule.Value != nil {
		switch typed := rule.Value.(type) {
		case []string:
			rawVals = make([]any, len(typed))
			for i, v := range typed {
				rawVals[i] = v
			}
		case []any:
			rawVals = typed
		default:
			return nil, invalid("in/not_in filter requires a non-empty slice of values")
		}
	}
	if len(rawVals) == 0 {
		return nil, invalid("in/not_in filter requires at least one value")
	}
	if len(rawVals) > MaxFilterInValues {
		return nil, invalid(fmt.Sprintf("in/not_in list exceeds max %d values", MaxFilterInValues))
	}
	out := make([]any, len(rawVals))
	for i, raw := range rawVals {
		val, err := coerceScalarValue(spec, raw)
		if err != nil {
			return nil, err
		}
		out[i] = val
	}
	return out, nil
}

func coerceScalarValue(spec allowlistedField, raw any) (any, error) {
	switch spec.kind {
	case filterKindString:
		return coerceStringValue(raw, false)
	case filterKindEnum:
		s, err := coerceStringValue(raw, true)
		if err != nil {
			return nil, err
		}
		if _, ok := spec.enumValues[s]; !ok {
			return nil, invalid(fmt.Sprintf("invalid enum value %q for %s", s, spec.column))
		}
		return s, nil
	case filterKindTime:
		return coerceTimeValue(raw)
	default:
		return nil, invalid("unsupported filter field type")
	}
}

func coerceStringValue(raw any, nonEmpty bool) (string, error) {
	s, ok := raw.(string)
	if !ok {
		return "", invalid("expected string filter value")
	}
	if strings.ContainsRune(s, '\x00') {
		return "", invalid("filter value must not contain NUL bytes")
	}
	if nonEmpty && strings.TrimSpace(s) == "" {
		return "", invalid("filter value must not be empty")
	}
	return s, nil
}

func coerceTimeValue(raw any) (time.Time, error) {
	switch v := raw.(type) {
	case time.Time:
		if v.IsZero() {
			return time.Time{}, invalid("timestamp filter value must not be zero")
		}
		return v.UTC(), nil
	case *time.Time:
		if v == nil || v.IsZero() {
			return time.Time{}, invalid("timestamp filter value must not be zero")
		}
		return v.UTC(), nil
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" || strings.ContainsRune(trimmed, '\x00') {
			return time.Time{}, invalid("invalid timestamp filter value")
		}
		parsed, err := time.Parse(time.RFC3339Nano, trimmed)
		if err != nil {
			return time.Time{}, invalid("timestamp filter value must be RFC3339")
		}
		return parsed.UTC(), nil
	default:
		return time.Time{}, invalid("expected time.Time or RFC3339 string filter value")
	}
}
