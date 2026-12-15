package product

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/asset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/auditlog"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaign"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/campaignpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/channelconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/contentdraft"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/docsourceconnection"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/docsyncitem"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/evidencesource"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/kitartifactrevision"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/kitmember"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/kitrevision"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/organization"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/publicationattempt"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/release"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releaseclaimversion"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releaseevidence"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/releasekit"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/scheduledpost"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/socialset"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/voicenote"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/ent/webhooksubscription"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/dbtest"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/database/paging"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/publishing"
	"github.com/PlaybookMediaLLC/screenshot-studio/services/internal/tenantctx"
	"github.com/lucsky/cuid"
)

func tenantSessionCtx(ctx context.Context, actor Actor) context.Context {
	return tenantctx.WithTenantViewer(ctx, tenantctx.TenantViewer{
		OrganizationID: actor.OrganizationID,
		UserID:         actor.UserID,
		SessionID:      actor.SessionID,
		Role:           "owner",
		ActorKind:      tenantctx.ActorKindSession,
		RequestID:      actor.RequestID,
	})
}

func TestGraphEdgesZeroDDLTraversalsAndNamedEdges(t *testing.T) {
	w := newTestWorkspace(t)
	ctx := tenantSessionCtx(w.ctx, w.owner)
	sysCtx := tenantctx.WithSystemViewer(w.ctx, tenantctx.SystemViewer{Reason: "test:graph-edges-fixture"})

	// 1. Identity & Workspace graph: Organization <-> Member <-> User, Organization <-> Session.
	orgRow, err := w.db.Client.Organization.Query().
		Where(organization.ID(w.org)).
		WithMembers(func(q *ent.MemberQuery) { q.WithUser() }).
		WithSessions().
		Only(sysCtx)
	if err != nil {
		t.Fatalf("identity eager load: %v", err)
	}
	if len(orgRow.Edges.Members) != 1 || orgRow.Edges.Members[0].Edges.User == nil || orgRow.Edges.Members[0].Edges.User.ID != w.owner.UserID {
		t.Fatalf("unexpected organization->members->user edges: %+v", orgRow.Edges.Members)
	}
	if len(orgRow.Edges.Sessions) != 1 || orgRow.Edges.Sessions[0].ID != w.owner.SessionID {
		t.Fatalf("unexpected organization->sessions edge: %+v", orgRow.Edges.Sessions)
	}

	// 2. Release & Campaign graph + Named Edges (WithNamedPosts).
	rel, err := w.repo.CreateRelease(ctx, w.owner, CreateReleaseInput{
		Title:            "Graph Traversal Release",
		BenefitStatement: "Fluent Ent edges without DDL changes.",
		IdempotencyKey:   "graph-rel-" + w.id,
	})
	if err != nil {
		t.Fatalf("create release: %v", err)
	}
	relID := rel.Release.ID
	camp, err := w.repo.CreateCampaign(ctx, w.owner, CreateCampaignInput{
		Name:      "Graph Campaign",
		Objective: "Verify graph traversals and named edges",
		ReleaseID: &relID,
		Angles:    []CampaignAngleInput{{Title: "Speed", Hook: "Cut SQL round-trips"}},
		Posts: []CampaignPostInput{
			{Channel: "x", Copy: "Draft copy one"},
			{Channel: "linkedin", Copy: "Draft copy two"},
			{Channel: "x", Copy: "Draft copy three"},
		},
	})
	if err != nil {
		t.Fatalf("create campaign: %v", err)
	}
	// Move post 0 -> READY_FOR_REVIEW -> APPROVED; post 1 -> READY_FOR_REVIEW; post 2 stays DRAFT.
	w.exec(t, `UPDATE campaign_post SET status='APPROVED' WHERE id=$1`, camp.Posts[0].ID)
	w.exec(t, `UPDATE campaign_post SET status='READY_FOR_REVIEW' WHERE id=$1`, camp.Posts[1].ID)

	// Traverse Release -> Campaigns -> Posts.
	traversedPosts, err := w.db.Client.Release.Query().
		Where(release.ID(relID)).
		QueryCampaigns().
		Where(campaign.HasPostsWith(campaignpost.StatusEQ(campaignpost.StatusAPPROVED))).
		QueryPosts().
		Order(ent.Asc(campaignpost.FieldID)).
		All(ctx)
	if err != nil {
		t.Fatalf("release->campaigns->posts traversal: %v", err)
	}
	if len(traversedPosts) != 3 {
		t.Fatalf("expected 3 traversed campaign posts, got %d", len(traversedPosts))
	}

	// Named edges on Campaign: load approved & pending slices in one query.
	loadedCamp, err := w.db.Client.Campaign.Query().
		Where(campaign.ID(camp.ID)).
		WithNamedPosts("approved", func(q *ent.CampaignPostQuery) {
			q.Where(campaignpost.StatusEQ(campaignpost.StatusAPPROVED))
		}).
		WithNamedPosts("pending", func(q *ent.CampaignPostQuery) {
			q.Where(campaignpost.StatusEQ(campaignpost.StatusREADY_FOR_REVIEW))
		}).
		Only(ctx)
	if err != nil {
		t.Fatalf("named posts query: %v", err)
	}
	approvedPosts, err := loadedCamp.NamedPosts("approved")
	if err != nil || len(approvedPosts) != 1 || approvedPosts[0].ID != camp.Posts[0].ID {
		t.Fatalf("named approved posts = %+v err=%v", approvedPosts, err)
	}
	pendingPosts, err := loadedCamp.NamedPosts("pending")
	if err != nil || len(pendingPosts) != 1 || pendingPosts[0].ID != camp.Posts[1].ID {
		t.Fatalf("named pending posts = %+v err=%v", pendingPosts, err)
	}

	// 3. Content & Publishing graph: SocialSet <-> ChannelConnection <-> ScheduledPost <-> PublicationAttempt; ContentDraft <-> ContentDraftRevision.
	setID := cuid.New()
	connID := cuid.New()
	draftID := cuid.New()
	revID := cuid.New()
	spID := cuid.New()
	attID := cuid.New()
	w.exec(t, `INSERT INTO social_set (id,"organizationId",name,"publicSlug","createdAt","updatedAt") VALUES ($1,$2,'Main Set',$3,now(),now())`, setID, w.org, "set-"+setID)
	w.exec(t, `INSERT INTO channel_connection (id,"organizationId",provider,"externalAccountId",platform,"providerSettings","secretReference",status,"socialSetId","createdByUserId","createdAt","updatedAt") VALUES ($1,$2,'social','ext-1','x','{}'::jsonb,'SOCIAL_API_KEY','ACTIVE',$3,$4,now(),now())`, connID, w.org, setID, w.owner.UserID)
	w.exec(t, `INSERT INTO content_draft (id,"organizationId",title,body,"plainText","assetIds","channelConnectionIds","socialSetId","createdAt","updatedAt") VALUES ($1,$2,'Draft','[]'::jsonb,'hello','[]'::jsonb,'[]'::jsonb,$3,now(),now())`, draftID, w.org, setID)
	w.exec(t, `INSERT INTO content_draft_revision (id,"organizationId","contentDraftId",version,title,body,"plainText","createdAt") VALUES ($1,$2,$3,1,'Draft','[]'::jsonb,'hello',now())`, revID, w.org, draftID)
	w.exec(t, `INSERT INTO scheduled_post (id,"organizationId","contentDraftId","channelConnectionId","socialSetId","scheduledFor",status,caption,"idempotencyKey","createdAt","updatedAt") VALUES ($1,$2,$3,$4,$5,now(),'SCHEDULED','cap',$6,now(),now())`, spID, w.org, draftID, connID, setID, "idem-"+spID)
	w.exec(t, `INSERT INTO publication_attempt (id,"organizationId","scheduledPostId","attemptNumber","startedAt") VALUES ($1,$2,$3,1,now())`, attID, w.org, spID)

	loadedSet, err := w.db.Client.SocialSet.Query().
		Where(socialset.ID(setID)).
		WithChannelConnections(func(q *ent.ChannelConnectionQuery) {
			q.WithScheduledPosts(func(sq *ent.ScheduledPostQuery) {
				sq.WithAttempts().WithContentDraft(func(dq *ent.ContentDraftQuery) {
					dq.WithRevisions()
				})
			})
		}).
		Only(ctx)
	if err != nil {
		t.Fatalf("social_set nested eager load: %v", err)
	}
	if len(loadedSet.Edges.ChannelConnections) != 1 ||
		len(loadedSet.Edges.ChannelConnections[0].Edges.ScheduledPosts) != 1 ||
		len(loadedSet.Edges.ChannelConnections[0].Edges.ScheduledPosts[0].Edges.Attempts) != 1 ||
		loadedSet.Edges.ChannelConnections[0].Edges.ScheduledPosts[0].Edges.ContentDraft == nil ||
		len(loadedSet.Edges.ChannelConnections[0].Edges.ScheduledPosts[0].Edges.ContentDraft.Edges.Revisions) != 1 {
		t.Fatalf("unexpected social_set publishing graph edges")
	}

	// 4. Release Evidence & Kits graph.
	evSrcID := cuid.New()
	evVerID := cuid.New()
	relEvID := cuid.New()
	kitID := cuid.New()
	qualID := cuid.New()
	kitRevID := cuid.New()
	artRevID := cuid.New()
	kitMemID := cuid.New()
	kitPinID := cuid.New()
	claimID := cuid.New()
	claimVerID := cuid.New()
	kitArtClaimID := cuid.New()
	sha64 := strings.Repeat("a", 64)
	w.exec(t, `INSERT INTO platform_evidence_source (id,"organizationId",kind,"identitySha256","createdAt") VALUES ($1,$2,'TEXT',$3,now())`, evSrcID, w.org, sha64)
	w.exec(t, `INSERT INTO platform_evidence_version (id,"organizationId","sourceId",version,format,origin,"rawSha256","normalizedSha256","normalizationVersion","normalizedText","observedAt","authorId","createdAt") VALUES ($1,$2,$3,1,'TEXT','HUMAN',$4,$4,'v1','Evidence text',now(),$5,now())`, evVerID, w.org, evSrcID, sha64, w.owner.UserID)
	w.exec(t, `INSERT INTO platform_release_evidence (id,"organizationId","releaseId","evidenceVersionId",purpose,"attachedByUserId","createdAt") VALUES ($1,$2,$3,$4,'support',$5,now())`, relEvID, w.org, relID, evVerID, w.owner.UserID)
	w.exec(t, `INSERT INTO platform_release_qualification (id,"organizationId","releaseId",version,"aggregateRevision",rollout,"sourceUrls","schemaVersion",requirements,"authorKind","authorId","createdAt") VALUES ($1,$2,$3,1,1,'GENERAL','[]'::jsonb,1,'[]'::jsonb,'session',$4,now())`, qualID, w.org, relID, w.owner.UserID)
	w.exec(t, `INSERT INTO platform_release_kit (id,"organizationId","releaseId","lastVersion","createdAt") VALUES ($1,$2,$3,1,now())`, kitID, w.org, relID)
	w.exec(t, `INSERT INTO platform_release_kit_revision (id,"organizationId","releaseId","kitId",version,"qualificationRevisionId","approverUserId","requestedByUserId",state,manifest,"createdAt") VALUES ($1,$2,$3,$4,1,$5,$6,$6,'DRAFT','{}'::jsonb,now())`, kitRevID, w.org, relID, kitID, qualID, w.owner.UserID)
	w.exec(t, `INSERT INTO platform_kit_artifact_revision (id,"organizationId","releaseId",kind,"audienceId",classification,snapshot,"snapshotSha256","claimLinks","claimMapSha256","createdAt") VALUES ($1,$2,$3,'FACT_SHEET','aud-1','INTERNAL_MATERIAL','{}'::jsonb,$4,'[]'::jsonb,$4,now())`, artRevID, w.org, relID, sha64)
	w.exec(t, `INSERT INTO platform_kit_member (id,"organizationId","releaseId","kitRevisionId","artifactRevisionId","audienceId","requirementId","displayOrder","createdAt") VALUES ($1,$2,$3,$4,$5,'aud-1','aud-1:FACT_SHEET',0,now())`, kitMemID, w.org, relID, kitRevID, artRevID)
	w.exec(t, `INSERT INTO platform_kit_source_pin (id,"organizationId","releaseId","kitRevisionId","sourceId","acknowledgedSequence","evidenceVersionIds","createdAt") VALUES ($1,$2,$3,$4,$5,1,jsonb_build_array($6::text),now())`, kitPinID, w.org, relID, kitRevID, evSrcID, evVerID)
	w.exec(t, `INSERT INTO platform_release_claim (id,"organizationId","releaseId","createdAt") VALUES ($1,$2,$3,now())`, claimID, w.org, relID)
	w.exec(t, `INSERT INTO platform_release_claim_version (id,"organizationId","releaseId","claimId",version,text,qualifiers,"contentSha256",origin,"authorId","createdAt") VALUES ($1,$2,$3,$4,1,'Fast edges','{}'::jsonb,$5,'HUMAN',$6,now())`, claimVerID, w.org, relID, claimID, sha64, w.owner.UserID)
	w.exec(t, `INSERT INTO platform_kit_artifact_claim (id,"organizationId","releaseId","artifactRevisionId","nodeId","claimId","claimVersionId","createdAt") VALUES ($1,$2,$3,$4,'n1',$5,$6,now())`, kitArtClaimID, w.org, relID, artRevID, claimID, claimVerID)

	loadedRel, err := w.db.Client.Release.Query().
		Where(release.ID(relID)).
		WithEvidence(func(q *ent.ReleaseEvidenceQuery) {
			q.WithEvidenceVersion(func(vq *ent.EvidenceVersionQuery) {
				vq.WithSource()
			})
		}).
		WithReleaseKit(func(kq *ent.ReleaseKitQuery) {
			kq.WithRevisions(func(rq *ent.KitRevisionQuery) {
				rq.WithMembers(func(mq *ent.KitMemberQuery) {
					mq.WithArtifactRevision(func(aq *ent.KitArtifactRevisionQuery) {
						aq.WithArtifactClaims()
					})
				}).WithSourcePins()
			})
		}).
		Only(ctx)
	if err != nil {
		t.Fatalf("release evidence & kits eager load: %v", err)
	}
	if len(loadedRel.Edges.Evidence) != 1 ||
		loadedRel.Edges.Evidence[0].Edges.EvidenceVersion == nil ||
		loadedRel.Edges.Evidence[0].Edges.EvidenceVersion.Edges.Source == nil ||
		loadedRel.Edges.Evidence[0].Edges.EvidenceVersion.Edges.Source.ID != evSrcID {
		t.Fatalf("unexpected release->evidence->version->source graph")
	}
	if loadedRel.Edges.ReleaseKit == nil ||
		len(loadedRel.Edges.ReleaseKit.Edges.Revisions) != 1 ||
		len(loadedRel.Edges.ReleaseKit.Edges.Revisions[0].Edges.Members) != 1 ||
		len(loadedRel.Edges.ReleaseKit.Edges.Revisions[0].Edges.SourcePins) != 1 ||
		loadedRel.Edges.ReleaseKit.Edges.Revisions[0].Edges.Members[0].Edges.ArtifactRevision == nil ||
		len(loadedRel.Edges.ReleaseKit.Edges.Revisions[0].Edges.Members[0].Edges.ArtifactRevision.Edges.ArtifactClaims) != 1 {
		t.Fatalf("unexpected release->kit->revision->members/source_pins/artifact_claims graph")
	}
	loadedClaimVer, err := w.db.Client.ReleaseClaimVersion.Query().
		Where(releaseclaimversion.ID(claimVerID)).
		WithClaim().
		Only(ctx)
	if err != nil || loadedClaimVer.Edges.Claim == nil || loadedClaimVer.Edges.Claim.ID != claimID {
		t.Fatalf("release_claim_version->claim eager load: %+v err=%v", loadedClaimVer, err)
	}
	_ = evidencesource.FieldID
	_ = releaseevidence.FieldID
	_ = releasekit.FieldID
	_ = kitrevision.FieldID
	_ = kitmember.FieldID
	_ = kitartifactrevision.FieldID

	// 5. Voice & DocSync per-user graphs.
	vnID := cuid.New()
	vtrID := cuid.New()
	varID := cuid.New()
	w.exec(t, `INSERT INTO voice_note (id,"organizationId","ownerUserId","clientNoteId","recordedAt","recordedTimeZone","receivedAt","createdAt","updatedAt") VALUES ($1,$2,$3,$4,now(),'UTC',now(),now(),now())`, vnID, w.org, w.owner.UserID, "cn-"+vnID)
	w.exec(t, `INSERT INTO voice_transcript_revision (id,"organizationId","noteId","clientRevisionId",origin,text,segments,"createdByUserId","createdAt") VALUES ($1,$2,$3,$4,'on_device','hello','[]'::jsonb,$5,now())`, vtrID, w.org, vnID, "cr-"+vtrID, w.owner.UserID)
	w.exec(t, `INSERT INTO voice_audio_run (id,"organizationId","noteId","runIndex","startOffsetMs","contentType",bytes,sha256,"objectKey",status,"createdAt","updatedAt") VALUES ($1,$2,$3,0,0,'audio/webm',128,$4,'voice/'||$1,'available',now(),now())`, varID, w.org, vnID, sha64)

	loadedVoice, err := w.db.Client.VoiceNote.Query().
		Where(voicenote.ID(vnID)).
		WithTranscriptRevisions().
		WithAudioRuns().
		Only(ctx)
	if err != nil {
		t.Fatalf("voice_note eager load: %v", err)
	}
	if len(loadedVoice.Edges.TranscriptRevisions) != 1 || len(loadedVoice.Edges.AudioRuns) != 1 {
		t.Fatalf("unexpected voice_note edges: revs=%d runs=%d", len(loadedVoice.Edges.TranscriptRevisions), len(loadedVoice.Edges.AudioRuns))
	}

	docConnID := cuid.New()
	docBindID := cuid.New()
	docItemID := cuid.New()
	docConfID := cuid.New()
	w.exec(t, `INSERT INTO doc_source_connection (id,organization_id,owner_user_id,provider,external_account_id,encrypted_credentials,created_at,updated_at) VALUES ($1,$2,$3,'NOTION',$4,'sealed',now(),now())`, docConnID, w.org, w.owner.UserID, "ext-"+docConnID)
	w.exec(t, `INSERT INTO doc_sync_binding (id,organization_id,owner_user_id,connection_id,provider,external_container_id,container_kind,dante_folder_id,created_at,updated_at) VALUES ($1,$2,$3,$4,'NOTION','cont-1','NOTION_DATABASE','folder-1',now(),now())`, docBindID, w.org, w.owner.UserID, docConnID)
	w.exec(t, `INSERT INTO doc_sync_item (id,organization_id,owner_user_id,binding_id,connection_id,provider,external_item_id,dante_script_id,dante_folder_id,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,'NOTION','item-1','script-1','folder-1',now(),now())`, docItemID, w.org, w.owner.UserID, docBindID, docConnID)
	w.exec(t, `INSERT INTO doc_sync_conflict (id,organization_id,owner_user_id,item_id,detected_at) VALUES ($1,$2,$3,$4,now())`, docConfID, w.org, w.owner.UserID, docItemID)

	conflicts, err := w.db.Client.DocSourceConnection.Query().
		Where(docsourceconnection.ID(docConnID)).
		QueryBindings().
		QueryItems().
		Where(docsyncitem.ID(docItemID)).
		QueryConflicts().
		All(ctx)
	if err != nil {
		t.Fatalf("docsync traversal: %v", err)
	}
	if len(conflicts) != 1 || conflicts[0].ID != docConfID {
		t.Fatalf("unexpected docsync conflicts: %+v", conflicts)
	}

	// 6. Audit & Webhooks graph.
	audID := cuid.New()
	outboxID := cuid.New()
	drainID := cuid.New()
	drainDelID := cuid.New()
	w.exec(t, `INSERT INTO audit_log (id,"organizationId","createdAt","requestId","actorType",action,outcome,"entityType") VALUES ($1,$2,now(),'req-1','SERVICE','test.graph','SUCCEEDED','campaign')`, audID, w.org)
	w.exec(t, `INSERT INTO audit_outbox (id,"auditLogId","createdAt") VALUES ($1,$2,now())`, outboxID, audID)
	w.exec(t, `INSERT INTO audit_drain (id,"organizationId",enabled,name,provider,endpoint,"encryptedSigningSecret","createdAt","updatedAt") VALUES ($1,$2,true,'SIEM','GENERIC','https://example.com/drain','sealed',now(),now())`, drainID, w.org)
	w.exec(t, `INSERT INTO audit_drain_delivery (id,"drainId","outboxId",status,"attemptCount","nextAttemptAt","createdAt","updatedAt") VALUES ($1,$2,$3,'PENDING',0,now(),now(),now())`, drainDelID, drainID, outboxID)

	loadedAudit, err := w.db.Client.AuditLog.Query().
		Where(auditlog.ID(audID)).
		WithOutbox(func(oq *ent.AuditOutboxQuery) {
			oq.WithDeliveries(func(dq *ent.AuditDrainDeliveryQuery) {
				dq.WithDrain()
			})
		}).
		Only(ctx)
	if err != nil {
		t.Fatalf("audit eager load: %v", err)
	}
	if loadedAudit.Edges.Outbox == nil ||
		len(loadedAudit.Edges.Outbox.Edges.Deliveries) != 1 ||
		loadedAudit.Edges.Outbox.Edges.Deliveries[0].Edges.Drain == nil ||
		loadedAudit.Edges.Outbox.Edges.Deliveries[0].Edges.Drain.ID != drainID {
		t.Fatalf("unexpected audit->outbox->deliveries->drain edges")
	}

	whSubID := cuid.New()
	whDelID := cuid.New()
	whAttID := cuid.New()
	w.exec(t, `INSERT INTO webhook_subscription (id,"organizationId",name,url,events,enabled,"encryptedSecret","createdAt","updatedAt") VALUES ($1,$2,'Hook','https://example.com/hook','["post.published"]'::jsonb,true,'sealed',now(),now())`, whSubID, w.org)
	w.exec(t, `INSERT INTO webhook_delivery (id,"organizationId","subscriptionId","eventId","eventType",body,status,attempts,"nextAttemptAt","createdAt","updatedAt") VALUES ($1,$2,$3,'ev-1','post.published','{}','PENDING',0,now(),now(),now())`, whDelID, w.org, whSubID)
	w.exec(t, `INSERT INTO webhook_delivery_attempt (id,"organizationId","deliveryId","attemptNumber","startedAt","durationMs",outcome) VALUES ($1,$2,$3,1,now(),12,'SUCCEEDED')`, whAttID, w.org, whDelID)

	loadedSub, err := w.db.Client.WebhookSubscription.Query().
		Where(webhooksubscription.ID(whSubID)).
		WithDeliveries(func(dq *ent.WebhookDeliveryQuery) {
			dq.WithDeliveryAttempts()
		}).
		Only(ctx)
	if err != nil {
		t.Fatalf("webhook eager load: %v", err)
	}
	if len(loadedSub.Edges.Deliveries) != 1 || len(loadedSub.Edges.Deliveries[0].Edges.DeliveryAttempts) != 1 {
		t.Fatalf("unexpected webhook->deliveries->delivery_attempts edges")
	}
	_ = channelconnection.FieldID
	_ = contentdraft.FieldID
	_ = publicationattempt.FieldID
	_ = scheduledpost.FieldID
}

func TestCampaignPaginationOpaqueCursorEliminatesLookupAndPreservesLegacy(t *testing.T) {
	w := newTestWorkspace(t)
	recordedClient, recorder := dbtest.NewRecordedClient(w.db)
	repo := NewConfiguration(recordedClient)

	rel, err := repo.CreateRelease(w.ctx, w.owner, CreateReleaseInput{
		Title:            "Paged Release",
		BenefitStatement: "Stateless keyset cursors.",
		IdempotencyKey:   "paged-rel-" + w.id,
	})
	if err != nil {
		t.Fatalf("create release: %v", err)
	}
	relID := rel.Release.ID
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	createdIDs := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		c, err := repo.CreateCampaign(w.ctx, w.owner, CreateCampaignInput{
			Name:      fmt.Sprintf("Paged Campaign %02d", i),
			Objective: "Verify stateless opaque cursor",
			ReleaseID: &relID,
		})
		if err != nil {
			t.Fatalf("create campaign %d: %v", i, err)
		}
		w.exec(t, `UPDATE campaign SET "createdAt"=$2, "updatedAt"=$2 WHERE id=$1`, c.ID, base.Add(time.Duration(i)*time.Minute))
		createdIDs = append(createdIDs, c.ID)
	}

	page1, err := repo.ListCampaignsPage(w.ctx, w.owner, CampaignListFilter{ReleaseID: relID, Limit: 2})
	if err != nil || len(page1.Campaigns) != 2 || page1.NextCursor == nil {
		t.Fatalf("page1=%+v err=%v", page1, err)
	}
	if !strings.HasPrefix(*page1.NextCursor, paging.CursorPrefixV1) {
		t.Fatalf("expected signed v1 cursor, got %q", *page1.NextCursor)
	}
	if page1.Campaigns[0].Release == nil || page1.Campaigns[0].Release.Title != "Paged Release" {
		t.Fatalf("expected eager-loaded release link, got %+v", page1.Campaigns[0].Release)
	}

	// Measure page 2 with signed v1 cursor (no cursor-lookup SELECT).
	recorder.Reset()
	page2Opaque, err := repo.ListCampaignsPage(w.ctx, w.owner, CampaignListFilter{ReleaseID: relID, Limit: 2, Cursor: *page1.NextCursor})
	if err != nil || len(page2Opaque.Campaigns) != 2 || page2Opaque.NextCursor == nil {
		t.Fatalf("page2Opaque=%+v err=%v", page2Opaque, err)
	}
	opaqueQueries := recorder.Count()

	// Measure page 2 with legacy raw CUID cursor (performs cursor-lookup SELECT).
	recorder.Reset()
	page2Legacy, err := repo.ListCampaignsPage(w.ctx, w.owner, CampaignListFilter{ReleaseID: relID, Limit: 2, Cursor: page1.Campaigns[1].ID})
	if err != nil || len(page2Legacy.Campaigns) != 2 {
		t.Fatalf("page2Legacy=%+v err=%v", page2Legacy, err)
	}
	legacyQueries := recorder.Count()

	if page2Opaque.Campaigns[0].ID != page2Legacy.Campaigns[0].ID || page2Opaque.Campaigns[1].ID != page2Legacy.Campaigns[1].ID {
		t.Fatalf("opaque vs legacy page2 mismatch: %+v vs %+v", page2Opaque.Campaigns, page2Legacy.Campaigns)
	}
	if opaqueQueries >= legacyQueries {
		t.Fatalf("expected stateless v1 cursor to execute fewer queries than legacy raw-ID cursor: opaque=%d legacy=%d", opaqueQueries, legacyQueries)
	}
	t.Logf("ListCampaignsPage page2 query count: signed_v1=%d legacy_raw_id=%d (saved %d SELECT)", opaqueQueries, legacyQueries, legacyQueries-opaqueQueries)

	// Tampered v1 cursor MUST fail closed with ErrInvalidInput.
	tampered := *page1.NextCursor + "x"
	if _, err := repo.ListCampaignsPage(w.ctx, w.owner, CampaignListFilter{ReleaseID: relID, Limit: 2, Cursor: tampered}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("tampered cursor err = %v, want ErrInvalidInput", err)
	}

	// Sort-mismatched v1 cursor (createdAt cursor passed to sort=updated) MUST fail closed with ErrInvalidInput.
	if _, err := repo.ListCampaignsPage(w.ctx, w.owner, CampaignListFilter{ReleaseID: relID, Limit: 2, Sort: "updated", Cursor: *page1.NextCursor}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("sort-mismatched cursor err = %v, want ErrInvalidInput", err)
	}

	// Legacy cursor outside collection MUST still return publishing.ErrNotFound.
	unrelated, err := repo.CreateCampaign(w.ctx, w.owner, CreateCampaignInput{Name: "No Release", Objective: "Outside"})
	if err != nil {
		t.Fatalf("create unrelated campaign: %v", err)
	}
	if _, err := repo.ListCampaignsPage(w.ctx, w.owner, CampaignListFilter{ReleaseID: relID, Limit: 2, Cursor: unrelated.ID}); !errors.Is(err, publishing.ErrNotFound) {
		t.Fatalf("legacy cursor outside collection err = %v, want ErrNotFound", err)
	}
	_ = createdIDs
}

func TestGetCampaignAndApprovalsEagerLoadingQueryBudgets(t *testing.T) {
	w := newTestWorkspace(t)
	recordedClient, recorder := dbtest.NewRecordedClient(w.db)
	repo := NewConfiguration(recordedClient)

	rel, err := repo.CreateRelease(w.ctx, w.owner, CreateReleaseInput{
		Title:            "Eager Budget Release",
		BenefitStatement: "Verify O(1) detail & approvals eager loading.",
		IdempotencyKey:   "eager-rel-" + w.id,
	})
	if err != nil {
		t.Fatalf("create release: %v", err)
	}
	relID := rel.Release.ID
	surfaceID := cuid.New()
	connID := cuid.New()
	w.exec(t, `INSERT INTO product_surface (id,"organizationId",name,slug,url,environment,"featureTags","screenshotAssetIds","createdAt","updatedAt") VALUES ($1,$2,'Main App',$3,'https://example.com','production','[]'::jsonb,'[]'::jsonb,now(),now())`, surfaceID, w.org, "surf-"+surfaceID)
	w.exec(t, `INSERT INTO channel_connection (id,"organizationId",provider,"externalAccountId",platform,"providerSettings","secretReference",status,"createdByUserId","createdAt","updatedAt") VALUES ($1,$2,'social','ext-budget','x','{}'::jsonb,'SOCIAL_API_KEY','ACTIVE',$3,now(),now())`, connID, w.org, w.owner.UserID)

	seedCampaign := func(n int) *CampaignDetail {
		t.Helper()
		angles := make([]CampaignAngleInput, n)
		posts := make([]CampaignPostInput, n)
		for i := 0; i < n; i++ {
			angles[i] = CampaignAngleInput{Title: fmt.Sprintf("Angle %d", i), Hook: fmt.Sprintf("Hook %d", i)}
			idx := i
			posts[i] = CampaignPostInput{AngleIndex: &idx, Channel: "x", Copy: fmt.Sprintf("Post copy %d", i)}
		}
		detail, err := repo.CreateCampaign(w.ctx, w.owner, CreateCampaignInput{
			Name:             fmt.Sprintf("Eager Campaign N=%d", n),
			Objective:        "Verify O(1) eager load",
			ReleaseID:        &relID,
			ProductSurfaceID: &surfaceID,
			Angles:           angles,
			Posts:            posts,
		})
		if err != nil {
			t.Fatalf("create campaign N=%d: %v", n, err)
		}
		for i := 0; i < n; i++ {
			assetID := cuid.New()
			caID := cuid.New()
			w.exec(t, `INSERT INTO asset (id,"organizationId","objectKey","mediaType",bytes,width,height,status,"createdAt","updatedAt") VALUES ($1,$2,$3,'image/png',512,1200,800,'UPLOADED',now(),now())`, assetID, w.org, fmt.Sprintf("org/%s/%s.png", w.org, assetID))
			w.exec(t, `INSERT INTO campaign_asset (id,"organizationId","campaignId","assetId",kind,"createdAt") VALUES ($1,$2,$3,$4,'HERO',now())`, caID, w.org, detail.ID, assetID)

			draftID := cuid.New()
			spID := cuid.New()
			w.exec(t, `INSERT INTO content_draft (id,"organizationId",title,body,"plainText","assetIds","channelConnectionIds","createdAt","updatedAt") VALUES ($1,$2,'D','[]'::jsonb,'t','[]'::jsonb,'[]'::jsonb,now(),now())`, draftID, w.org)
			w.exec(t, `INSERT INTO scheduled_post (id,"organizationId","contentDraftId","channelConnectionId","scheduledFor",status,caption,"idempotencyKey","createdAt","updatedAt") VALUES ($1,$2,$3,$4,now(),'SCHEDULED','c',$5,now(),now())`, spID, w.org, draftID, connID, "sp-"+spID)
			w.exec(t, `UPDATE campaign_post SET status='READY_FOR_REVIEW', "scheduledPostId"=$2 WHERE id=$1`, detail.Posts[i].ID, spID)
		}
		return detail
	}

	small := seedCampaign(2)
	large := seedCampaign(6)

	// Also seed an archived campaign with READY_FOR_REVIEW post to ensure HasCampaignWith filters it out.
	archivedCamp, err := repo.CreateCampaign(w.ctx, w.owner, CreateCampaignInput{
		Name:      "Archived Campaign",
		Objective: "Excluded from approval queue",
		Posts:     []CampaignPostInput{{Channel: "x", Copy: "Should not appear"}},
	})
	if err != nil {
		t.Fatalf("create archived campaign: %v", err)
	}
	w.exec(t, `UPDATE campaign SET status='ARCHIVED' WHERE id=$1`, archivedCamp.ID)
	w.exec(t, `UPDATE campaign_post SET status='READY_FOR_REVIEW' WHERE id=$1`, archivedCamp.Posts[0].ID)

	// Measure GetCampaign at N=2 vs N=6.
	recorder.Reset()
	gotSmall, err := repo.GetCampaign(w.ctx, w.owner, small.ID)
	if err != nil {
		t.Fatalf("GetCampaign small: %v", err)
	}
	smallCount := recorder.Count()
	if gotSmall.Release == nil || gotSmall.ProductSurface == nil || len(gotSmall.Angles) != 2 || len(gotSmall.Posts) != 2 || len(gotSmall.Assets) != 2 {
		t.Fatalf("incomplete GetCampaign small: release=%v surface=%v angles=%d posts=%d assets=%d",
			gotSmall.Release != nil, gotSmall.ProductSurface != nil, len(gotSmall.Angles), len(gotSmall.Posts), len(gotSmall.Assets))
	}
	if gotSmall.Posts[0].ScheduledPostStatus == nil || *gotSmall.Posts[0].ScheduledPostStatus != "SCHEDULED" {
		t.Fatalf("expected eager-loaded scheduledPostStatus=SCHEDULED, got %v", gotSmall.Posts[0].ScheduledPostStatus)
	}
	if gotSmall.Assets[0].Asset.MediaType != "image/png" || gotSmall.Assets[0].Asset.Width == nil || *gotSmall.Assets[0].Asset.Width != 1200 {
		t.Fatalf("expected eager-loaded asset projection, got %+v", gotSmall.Assets[0].Asset)
	}

	recorder.Reset()
	gotLarge, err := repo.GetCampaign(w.ctx, w.owner, large.ID)
	if err != nil {
		t.Fatalf("GetCampaign large: %v", err)
	}
	largeCount := recorder.Count()
	if len(gotLarge.Angles) != 6 || len(gotLarge.Posts) != 6 || len(gotLarge.Assets) != 6 {
		t.Fatalf("incomplete GetCampaign large: angles=%d posts=%d assets=%d", len(gotLarge.Angles), len(gotLarge.Posts), len(gotLarge.Assets))
	}
	if largeCount > smallCount {
		t.Fatalf("GetCampaign exhibits N+1 growth: N=2 ran %d queries, N=6 ran %d queries", smallCount, largeCount)
	}
	t.Logf("GetCampaign O(1) eager load verified: N=2 queries=%d, N=6 queries=%d", smallCount, largeCount)

	// Measure ListPendingApprovals (2+6=8 active posts; archived campaign excluded).
	recorder.Reset()
	approvals, err := repo.ListPendingApprovals(w.ctx, w.owner, 20, "")
	if err != nil {
		t.Fatalf("ListPendingApprovals: %v", err)
	}
	if len(approvals.Items) != 8 {
		t.Fatalf("expected 8 pending approvals (archived excluded), got %d", len(approvals.Items))
	}
	for _, item := range approvals.Items {
		if item.Campaign.ID == archivedCamp.ID {
			t.Fatalf("archived campaign leaked into ListPendingApprovals")
		}
		if item.Campaign.Name == "" || item.Campaign.Status == "" {
			t.Fatalf("missing eager-loaded campaign summary: %+v", item.Campaign)
		}
	}
	recorder.AssertBudget(t, dbtest.QueryBudget{
		Name:             "ListPendingApprovals",
		MaxQueries:       5,
		MaxDuplicates:    2,
		MaxTotalDuration: 500 * time.Millisecond,
		MaxSingleQuery:   200 * time.Millisecond,
	})
	_ = asset.FieldID
}

func TestRefactoredGraphTraversalsUseCompositeIndexes(t *testing.T) {
	w := newTestWorkspace(t)
	now := time.Now().UTC()

	checks := []struct {
		name  string
		query string
		args  []any
	}{
		{
			name:  "CampaignKeysetPage",
			query: `SELECT "id", "name", "releaseId", "createdAt" FROM "campaign" WHERE "organizationId" = $1 AND ("createdAt", "id") < ($2, $3) ORDER BY "createdAt" DESC, "id" DESC LIMIT 25`,
			args:  []any{w.org, now, "czzzzzzzzzzzzzzzzzzzzzzzz"},
		},
		{
			name:  "PendingApprovalsHasCampaignWith",
			query: `SELECT "id", "campaignId", "status" FROM "campaign_post" WHERE "organizationId" = $1 AND "status" = 'READY_FOR_REVIEW' AND EXISTS (SELECT "campaign"."id" FROM "campaign" WHERE "campaign"."id" = "campaign_post"."campaignId" AND "campaign"."organizationId" = $2 AND "campaign"."status" <> 'ARCHIVED') ORDER BY "id" ASC LIMIT 25`,
			args:  []any{w.org, w.org},
		},
		{
			name:  "CampaignAssetsEagerLoad",
			query: `SELECT "id", "campaignId", "assetId", "createdAt" FROM "campaign_asset" WHERE "organizationId" = $1 AND "campaignId" = $2 ORDER BY "createdAt" ASC, "id" ASC`,
			args:  []any{w.org, "c123456789012345678901234"},
		},
		{
			name:  "ChannelConnectionScheduledPostsTraversal",
			query: `SELECT "id" FROM "channel_connection" WHERE "organizationId" = $1 AND EXISTS (SELECT "scheduled_post"."id" FROM "scheduled_post" WHERE "scheduled_post"."channelConnectionId" = "channel_connection"."id" AND "scheduled_post"."id" = $2 AND "scheduled_post"."organizationId" = $3)`,
			args:  []any{w.org, "c123456789012345678901234", w.org},
		},
	}

	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			summary, err := dbtest.ExplainIndexPlan(w.ctx, w.db.SQL, tc.query, tc.args...)
			if err != nil {
				t.Fatalf("ExplainIndexPlan(%s): %v", tc.name, err)
			}
			if len(summary.SeqScanTables) > 0 {
				t.Fatalf("%s performed Seq Scan on %v; indexes=%v plan=%s", tc.name, summary.SeqScanTables, summary.IndexNames, summary.RawJSON)
			}
			if len(summary.IndexNames) == 0 {
				t.Fatalf("%s used no indexes; nodes=%v", tc.name, summary.NodeTypes)
			}
			t.Logf("%s indexes=%v exec=%.3fms", tc.name, summary.IndexNames, summary.ExecutionMS)
		})
	}
}
