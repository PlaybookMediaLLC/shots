package product

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/frontendsource"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/githubinstallation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasequalificationsource"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasesourcebinding"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasesourceobservation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/sourceapp"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/workspacegithubinstallation"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/paging"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/releasefacts"
)

type ReleaseSourceObservation struct {
	ID              string                      `json:"id"`
	Sequence        string                      `json:"sequence"`
	ProviderEventID *string                     `json:"providerEventId"`
	SourceUpdatedAt *time.Time                  `json:"sourceUpdatedAt"`
	OccurredAt      time.Time                   `json:"occurredAt"`
	ReceivedAt      time.Time                   `json:"receivedAt"`
	Origin          string                      `json:"origin"`
	Snapshot        releasefacts.SourceSnapshot `json:"snapshot"`
}

type ReleaseSource struct {
	ID                   string                    `json:"id"`
	SourceAppID          string                    `json:"sourceAppId"`
	SourceName           string                    `json:"sourceName"`
	Provider             string                    `json:"provider"`
	Kind                 string                    `json:"kind"`
	RepositoryID         string                    `json:"repositoryId"`
	ProviderObjectID     string                    `json:"providerObjectId"`
	CanonicalReleaseID   *string                   `json:"canonicalReleaseId"`
	Sequence             string                    `json:"sequence"`
	Available            bool                      `json:"available"`
	NeedsResolution      bool                      `json:"needsResolution"`
	SelectionNeedsReview bool                      `json:"selectionNeedsReview"`
	Current              *ReleaseSourceObservation `json:"current"`
	Selected             *ReleaseSourceObservation `json:"selected"`
}

type ReleaseSourcePage struct {
	Items      []ReleaseSource `json:"items"`
	NextCursor *string         `json:"nextCursor"`
}

type ReleaseSourceHistory struct {
	Source     ReleaseSource              `json:"source"`
	Items      []ReleaseSourceObservation `json:"items"`
	NextCursor *string                    `json:"nextCursor"`
}

type QualificationSource struct {
	BindingID        string                   `json:"bindingId"`
	SourceAppID      string                   `json:"sourceAppId"`
	Provider         string                   `json:"provider"`
	Kind             string                   `json:"kind"`
	RepositoryID     string                   `json:"repositoryId"`
	ProviderObjectID string                   `json:"providerObjectId"`
	Observation      ReleaseSourceObservation `json:"observation"`
}

func qualificationSourceBindings(ctx context.Context, client *ent.Client, org, releaseID string) ([]*ent.ReleaseSourceBinding, error) {
	rows, err := client.ReleaseSourceBinding.Query().Where(releasesourcebinding.OrganizationID(org), releasesourcebinding.CanonicalReleaseID(releaseID)).Order(ent.Asc(releasesourcebinding.FieldID)).Limit(201).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) > 200 {
		return nil, &SourceSelectionError{Reason: "SOURCE_LIMIT", ReleaseID: &releaseID}
	}
	return rows, nil
}

func qualificationSourcesNeedReview(ctx context.Context, client *ent.Client, org, releaseID string) (bool, error) {
	rows, err := qualificationSourceBindings(ctx, client, org, releaseID)
	if err != nil {
		return false, err
	}
	sources, err := releaseSourceRecords(ctx, client, org, rows)
	if err != nil {
		return false, err
	}
	for _, source := range sources {
		if !source.Available || source.NeedsResolution || source.SelectionNeedsReview {
			return true, nil
		}
	}
	return false, nil
}

func qualificationRevisionSources(ctx context.Context, client *ent.Client, org, releaseID, revisionID string) ([]QualificationSource, error) {
	pins, err := client.ReleaseQualificationSource.Query().Where(releasequalificationsource.OrganizationID(org), releasequalificationsource.ReleaseID(releaseID),
		releasequalificationsource.QualificationRevisionID(revisionID)).Order(ent.Asc(releasequalificationsource.FieldBindingID)).Limit(201).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(pins) > 200 {
		return nil, &SourceSelectionError{Reason: "SOURCE_LIMIT", ReleaseID: &releaseID}
	}
	result := []QualificationSource{}
	if len(pins) == 0 {
		return result, nil
	}
	bindingIDs, observationIDs := []string{}, []string{}
	for _, pin := range pins {
		bindingIDs, observationIDs = append(bindingIDs, pin.BindingID), append(observationIDs, pin.ObservationID)
	}
	bindings, err := client.ReleaseSourceBinding.Query().Where(releasesourcebinding.OrganizationID(org), releasesourcebinding.IDIn(bindingIDs...)).All(ctx)
	if err != nil {
		return nil, err
	}
	observations, err := client.ReleaseSourceObservation.Query().Where(releasesourceobservation.OrganizationID(org), releasesourceobservation.IDIn(observationIDs...)).All(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]*ent.ReleaseSourceBinding{}
	for _, binding := range bindings {
		byID[binding.ID] = binding
	}
	observed := map[string]*ent.ReleaseSourceObservation{}
	for _, observation := range observations {
		observed[observation.ID] = observation
	}
	for _, pin := range pins {
		binding, observation := byID[pin.BindingID], observed[pin.ObservationID]
		if binding == nil || observation == nil || observation.BindingID != binding.ID {
			return nil, publishing.ErrNotFound
		}
		result = append(result, QualificationSource{BindingID: binding.ID, SourceAppID: binding.SourceAppID, Provider: binding.Provider, Kind: string(binding.ObjectKind),
			RepositoryID: binding.RepositoryID, ProviderObjectID: binding.ProviderObjectID, Observation: releaseSourceObservation(observation)})
	}
	return result, nil
}

// Without a release filter, the inbox contains evidence still needing a source choice.
func (c *Configuration) ListReleaseSources(ctx context.Context, actor Actor, releaseID, cursor string) (*ReleaseSourcePage, error) {
	ctx = ensureActorViewer(ctx, actor)
	if releaseID != "" && !qualificationID(releaseID) {
		return nil, ErrInvalidInput
	}
	req, err := (paging.PageRequest{
		Limit:        50,
		DefaultLimit: 50,
		MaxLimit:     50,
		After:        cursor,
		SortField:    releasesourcebinding.FieldID,
		SortDir:      paging.Desc,
	}).Normalize()
	if err != nil {
		return nil, ErrInvalidInput
	}
	codec := paging.DefaultCodecFromEnv()
	var cursorKey *paging.CursorKey
	if cursor != "" {
		decoded, err := codec.DecodeOrResolve(cursor, releasesourcebinding.FieldID, paging.Desc, func(id string) (paging.CursorKey, error) {
			return paging.NewStringKey(id, id), nil
		})
		if err != nil && errors.Is(err, paging.ErrInvalidCursor) && !isVersionedCursorToken(cursor) && qualificationID(cursor) {
			decoded = paging.Cursor{
				SortField: releasesourcebinding.FieldID,
				SortDir:   paging.Desc,
				Key:       paging.NewStringKey(cursor, cursor),
				Legacy:    true,
			}
			err = nil
		}
		if err != nil {
			if errors.Is(err, paging.ErrInvalidCursor) {
				return nil, ErrInvalidInput
			}
			return nil, err
		}
		if decoded.Key.Kind != paging.KindString {
			return nil, ErrInvalidInput
		}
		key := decoded.Key
		cursorKey = &key
	}
	result := &ReleaseSourcePage{}
	if err := database.WithTxOptions(ctx, c.client, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(tx *ent.Tx) error {
		if err := NewConfiguration(tx.Client()).authorizeQualification(ctx, actor, "artifact:read"); err != nil {
			return err
		}
		query := tx.ReleaseSourceBinding.Query().Where(releasesourcebinding.OrganizationID(actor.OrganizationID))
		if releaseID != "" {
			query.Where(releasesourcebinding.CanonicalReleaseID(releaseID))
		} else {
			query.Where(releasesourcebinding.Or(releasesourcebinding.SelectedObservationIDIsNil(), releasesourcebinding.NeedsResolution(true), func(s *entsql.Selector) {
				s.Where(entsql.ColumnsNEQ(s.C(releasesourcebinding.FieldSelectedChangeSequence), s.C(releasesourcebinding.FieldChangeSequence)))
			}))
		}
		if cursorKey != nil {
			query.Where(paging.KeysetPredicate(releasesourcebinding.FieldID, "", paging.Desc, *cursorKey, false))
		}
		rows, err := query.Order(paging.OrderBy(releasesourcebinding.FieldID, "", paging.Desc, false)).Limit(req.FetchLimit()).All(ctx)
		if err != nil {
			return err
		}
		paged, err := paging.BuildPage(codec, req, rows, func(row *ent.ReleaseSourceBinding) paging.CursorKey {
			return paging.NewStringKey(row.ID, row.ID)
		}, nil)
		if err != nil {
			return err
		}
		result.NextCursor = paged.NextCursor
		result.Items, err = releaseSourceRecords(ctx, tx.Client(), actor.OrganizationID, paged.Items)
		return err
	}); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Configuration) GetReleaseSourceHistory(ctx context.Context, actor Actor, id, cursor string) (*ReleaseSourceHistory, error) {
	ctx = ensureActorViewer(ctx, actor)
	if !qualificationID(id) {
		return nil, ErrInvalidInput
	}
	req, err := (paging.PageRequest{
		Limit:        50,
		DefaultLimit: 50,
		MaxLimit:     50,
		After:        cursor,
		SortField:    releasesourceobservation.FieldSequence,
		SortDir:      paging.Desc,
	}).Normalize()
	if err != nil {
		return nil, ErrInvalidInput
	}
	codec := paging.DefaultCodecFromEnv()
	var cursorKey *paging.CursorKey
	if cursor != "" {
		if isVersionedCursorToken(cursor) {
			decoded, err := codec.Decode(cursor, releasesourceobservation.FieldSequence, paging.Desc)
			if err != nil || decoded.Key.Kind != paging.KindInt64 || decoded.Key.Int64 <= 0 {
				return nil, ErrInvalidInput
			}
			key := decoded.Key
			cursorKey = &key
		} else {
			before, err := strconv.ParseInt(cursor, 10, 64)
			if err != nil || before <= 0 || strconv.FormatInt(before, 10) != cursor {
				return nil, ErrInvalidInput
			}
			key := paging.NewInt64Key(before, cursor)
			cursorKey = &key
		}
	}
	var result *ReleaseSourceHistory
	if err := database.WithTxOptions(ctx, c.client, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(tx *ent.Tx) error {
		if err := NewConfiguration(tx.Client()).authorizeQualification(ctx, actor, "artifact:read"); err != nil {
			return err
		}
		binding, err := tx.ReleaseSourceBinding.Query().Where(releasesourcebinding.OrganizationID(actor.OrganizationID), releasesourcebinding.ID(id)).Only(ctx)
		if ent.IsNotFound(err) {
			return publishing.ErrNotFound
		} else if err != nil {
			return err
		}
		records, err := releaseSourceRecords(ctx, tx.Client(), actor.OrganizationID, []*ent.ReleaseSourceBinding{binding})
		if err != nil {
			return err
		}
		query := tx.ReleaseSourceObservation.Query().Where(releasesourceobservation.OrganizationID(actor.OrganizationID), releasesourceobservation.BindingID(id))
		if cursorKey != nil {
			query.Where(paging.KeysetPredicate(releasesourceobservation.FieldSequence, "", paging.Desc, *cursorKey, false))
		}
		rows, err := query.Order(paging.OrderBy(releasesourceobservation.FieldSequence, "", paging.Desc, false)).Limit(req.FetchLimit()).All(ctx)
		if err != nil {
			return err
		}
		paged, err := paging.BuildPage(codec, req, rows, func(row *ent.ReleaseSourceObservation) paging.CursorKey {
			return paging.NewInt64Key(row.Sequence, row.ID)
		}, nil)
		if err != nil {
			return err
		}
		result = &ReleaseSourceHistory{Source: records[0], Items: make([]ReleaseSourceObservation, 0, len(paged.Items))}
		if paged.HasNextPage && len(paged.Items) > 0 {
			// Preserve canonical decimal sequence cursor contract (ADR-0009 /
			// release_source_observations_integration_test.go) while also
			// accepting signed v1. cursors on input.
			next := strconv.FormatInt(paged.Items[len(paged.Items)-1].Sequence, 10)
			result.NextCursor = &next
		}
		for _, row := range paged.Items {
			result.Items = append(result.Items, releaseSourceObservation(row))
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return result, nil
}

func releaseSourceRecords(ctx context.Context, client *ent.Client, org string, rows []*ent.ReleaseSourceBinding) ([]ReleaseSource, error) {
	result := []ReleaseSource{}
	if len(rows) == 0 {
		return result, nil
	}
	sourceIDs, observationIDs := []string{}, []string{}
	for _, row := range rows {
		sourceIDs = append(sourceIDs, row.SourceAppID)
		for _, id := range []*string{row.CurrentObservationID, row.SelectedObservationID} {
			if id != nil {
				observationIDs = append(observationIDs, *id)
			}
		}
	}
	sources, err := client.SourceApp.Query().Where(sourceapp.OrganizationID(org), sourceapp.IDIn(sortedUnique(sourceIDs)...)).All(ctx)
	if err != nil {
		return nil, err
	}
	accessErrors, err := checkReleaseSourcesAccess(ctx, client, org, sources, nil)
	if err != nil {
		return nil, err
	}
	names, available := map[string]string{}, map[string]bool{}
	for _, source := range sources {
		names[source.ID] = source.Name
		if err := accessErrors[source.ID]; err != nil {
			if errors.Is(err, publishing.ErrForbidden) || errors.Is(err, publishing.ErrInvalidState) || errors.Is(err, publishing.ErrNotFound) {
				continue
			}
			return nil, err
		}
		available[source.ID] = true
	}
	observations, err := client.ReleaseSourceObservation.Query().Where(releasesourceobservation.OrganizationID(org), releasesourceobservation.IDIn(sortedUnique(observationIDs)...)).All(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*ReleaseSourceObservation, len(observations))
	for _, observation := range observations {
		record := releaseSourceObservation(observation)
		byID[observation.ID] = &record
	}
	for _, row := range rows {
		record := ReleaseSource{ID: row.ID, SourceAppID: row.SourceAppID, SourceName: names[row.SourceAppID], Provider: row.Provider, Kind: string(row.ObjectKind),
			RepositoryID: row.RepositoryID, ProviderObjectID: row.ProviderObjectID, CanonicalReleaseID: row.CanonicalReleaseID, Sequence: strconv.FormatInt(row.LastEventSequence, 10),
			Available: available[row.SourceAppID], NeedsResolution: row.NeedsResolution, SelectionNeedsReview: row.SelectedObservationID == nil || row.SelectedChangeSequence != row.ChangeSequence}
		if row.CurrentObservationID != nil {
			record.Current = byID[*row.CurrentObservationID]
		}
		if row.SelectedObservationID != nil {
			record.Selected = byID[*row.SelectedObservationID]
		}
		result = append(result, record)
	}
	return result, nil
}

func releaseSourceObservation(row *ent.ReleaseSourceObservation) ReleaseSourceObservation {
	return ReleaseSourceObservation{ID: row.ID, Sequence: strconv.FormatInt(row.Sequence, 10), ProviderEventID: row.ProviderEventID, SourceUpdatedAt: row.SourceUpdatedAt,
		OccurredAt: row.OccurredAt, ReceivedAt: row.ReceivedAt, Origin: string(row.Origin), Snapshot: row.Snapshot}
}

func checkReleaseSourcesAccess(ctx context.Context, client *ent.Client, org string, sources []*ent.SourceApp, preloadedFrontends map[string]*ent.FrontendSource) (map[string]error, error) {
	result := make(map[string]error, len(sources))
	if len(sources) == 0 {
		return result, nil
	}
	sourceByID := make(map[string]*ent.SourceApp, len(sources))
	frontends := make(map[string]*ent.FrontendSource, len(preloadedFrontends))
	for id, fe := range preloadedFrontends {
		frontends[id] = fe
	}
	missingFrontendIDs := []string{}
	for _, source := range sources {
		sourceByID[source.ID] = source
		if source.Provider != "github" && source.Status == sourceapp.StatusACTIVE {
			if _, ok := frontends[source.ID]; !ok {
				missingFrontendIDs = append(missingFrontendIDs, source.ID)
			}
		}
	}
	if len(missingFrontendIDs) > 0 {
		rows, err := client.FrontendSource.Query().
			Where(frontendsource.OrganizationID(org), frontendsource.IDIn(sortedUnique(missingFrontendIDs)...)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			frontends[row.ID] = row
		}
	}
	missingLinkedIDs := []string{}
	for _, source := range sources {
		if source.Provider != "github" && source.Status == sourceapp.StatusACTIVE {
			if fe := frontends[source.ID]; fe != nil && fe.GithubSourceID != "" {
				if _, ok := sourceByID[fe.GithubSourceID]; !ok {
					missingLinkedIDs = append(missingLinkedIDs, fe.GithubSourceID)
				}
			}
		}
	}
	if len(missingLinkedIDs) > 0 {
		rows, err := client.SourceApp.Query().
			Where(sourceapp.OrganizationID(org), sourceapp.IDIn(sortedUnique(missingLinkedIDs)...)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			sourceByID[row.ID] = row
		}
	}
	installIDs := []string{}
	collectGitHubInst := func(s *ent.SourceApp) {
		if s != nil && s.Status == sourceapp.StatusACTIVE && s.Provider == "github" && s.GithubInstallationID != nil && s.ExternalID != nil {
			installIDs = append(installIDs, *s.GithubInstallationID)
		}
	}
	for _, source := range sources {
		if source.Provider == "github" {
			collectGitHubInst(source)
		} else if source.Status == sourceapp.StatusACTIVE {
			if fe := frontends[source.ID]; fe != nil && fe.GithubSourceID != "" {
				collectGitHubInst(sourceByID[fe.GithubSourceID])
			}
		}
	}
	accessibleInst := map[string]bool{}
	if len(installIDs) > 0 {
		ids, err := client.WorkspaceGitHubInstallation.Query().Where(
			workspacegithubinstallation.OrganizationID(org),
			workspacegithubinstallation.GithubInstallationIDIn(sortedUnique(installIDs)...),
			func(s *entsql.Selector) {
				gi := entsql.Table(githubinstallation.Table)
				s.Join(gi).On(gi.C(githubinstallation.FieldID), s.C(workspacegithubinstallation.FieldGithubInstallationID))
				s.Where(entsql.EQ(gi.C(githubinstallation.FieldStatus), string(githubinstallation.StatusACTIVE)))
			},
		).Select(workspacegithubinstallation.FieldGithubInstallationID).Strings(ctx)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			accessibleInst[id] = true
		}
	}
	checkGitHub := func(s *ent.SourceApp) error {
		if s.Status != sourceapp.StatusACTIVE || s.Provider != "github" || s.GithubInstallationID == nil || s.ExternalID == nil {
			return publishing.ErrInvalidState
		}
		if !accessibleInst[*s.GithubInstallationID] {
			return publishing.ErrForbidden
		}
		return nil
	}
	for _, source := range sources {
		if source.Provider == "github" {
			result[source.ID] = checkGitHub(source)
			continue
		}
		if source.Status != sourceapp.StatusACTIVE {
			result[source.ID] = publishing.ErrInvalidState
			continue
		}
		fe := frontends[source.ID]
		if fe == nil {
			result[source.ID] = publishing.ErrNotFound
			continue
		}
		if fe.GithubSourceID != "" {
			linked := sourceByID[fe.GithubSourceID]
			if linked == nil {
				result[source.ID] = publishing.ErrNotFound
				continue
			}
			result[source.ID] = checkGitHub(linked)
		}
	}
	return result, nil
}
