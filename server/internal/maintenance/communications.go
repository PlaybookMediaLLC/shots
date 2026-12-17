package maintenance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lucsky/cuid"
	"golang.org/x/time/rate"
)

const (
	// communicationChunkSize matches flush granularity so consent and workspace
	// operational status are re-verified every ~12.5s at default 2 req/s.
	communicationChunkSize = 25
	communicationMaxPerRun = 500
	communicationRunBudget = 6 * time.Minute
	communicationFlushSize = 25
)

func communicationRateLimit() rate.Limit {
	if raw := strings.TrimSpace(os.Getenv("RESEND_RATE_LIMIT_PER_SECOND")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 {
			return rate.Limit(v)
		}
	}
	// Resend's default plan limit is 2 requests/second; paid plans can raise via env.
	return rate.Limit(2)
}

func pgTextArray(values []string) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, v := range values {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('"')
		for j := 0; j < len(v); j++ {
			if v[j] == '\\' || v[j] == '"' {
				b.WriteByte('\\')
			}
			b.WriteByte(v[j])
		}
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

func (s *Store) recoverCommunications(ctx context.Context) error {
	return transaction(ctx, s.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE customer_communication c SET status='SCHEDULED',"updatedAt"=now() WHERE status='PROCESSING' AND "updatedAt"<now()-interval '15 minutes' AND NOT EXISTS(SELECT 1 FROM communication_attempt a WHERE a."customerCommunicationId"=c.id AND a."completedAt" IS NULL)`); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `UPDATE customer_communication c SET status='FAILED',"updatedAt"=now() WHERE status='PROCESSING' AND "updatedAt"<now()-interval '15 minutes' RETURNING id,"organizationId"`)
		if err != nil {
			return err
		}
		var uncertain [][2]string
		for rows.Next() {
			var v [2]string
			if err = rows.Scan(&v[0], &v[1]); err != nil {
				rows.Close()
				return err
			}
			uncertain = append(uncertain, v)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(uncertain) == 0 {
			return nil
		}
		commIDs := make([]string, len(uncertain))
		audits := make([]auditEntry, len(uncertain))
		for i, v := range uncertain {
			commIDs[i] = v[0]
			audits[i] = auditEntry{
				org:        v[1],
				action:     "communication.delivery_recovery_required",
				entityType: "customer_communication",
				entityID:   v[0],
				outcome:    "FAILED",
				metadata:   map[string]string{"failureCode": "UNKNOWN_DELIVERY"},
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE communication_attempt SET "completedAt"=now(),"failureCode"='UNKNOWN_DELIVERY',outcome='FAILED' WHERE "customerCommunicationId" = ANY($1::text[]) AND "completedAt" IS NULL`, pgTextArray(commIDs)); err != nil {
			return err
		}
		return auditBatch(ctx, tx, audits)
	})
}

func (s *Store) Communications(ctx context.Context) (int, error) {
	if err := s.recoverCommunications(ctx); err != nil {
		return 0, err
	}
	runDeadline := time.Now().Add(communicationRunBudget)
	if ctxDeadline, ok := ctx.Deadline(); ok {
		safe := ctxDeadline.Add(-45 * time.Second)
		if safe.Before(runDeadline) {
			runDeadline = safe
		}
	}
	if !time.Now().Before(runDeadline) {
		return 0, nil
	}
	// Fail before claiming if delivery is not configured, leaving mail retryable.
	if s.Mail == nil || s.Mail.APIKey == "" || s.Mail.From == "" || s.Mail.SigningSecret == "" {
		var hasDue bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM customer_communication WHERE channel='EMAIL' AND status='SCHEDULED' AND "scheduledFor"<=now())`).Scan(&hasDue); err != nil {
			return 0, err
		}
		if hasDue {
			return 0, fmt.Errorf("maintenance email configuration incomplete")
		}
		return 0, nil
	}
	type claimedComm struct {
		id          string
		org         string
		scheduledAt time.Time
		operational bool
	}
	rows, err := s.DB.QueryContext(ctx, `WITH claimed AS (
		SELECT id
		FROM customer_communication
		WHERE channel='EMAIL' AND status='SCHEDULED' AND "scheduledFor"<=now()
		ORDER BY "scheduledFor", id
		LIMIT 25
		FOR UPDATE SKIP LOCKED
	)
	UPDATE customer_communication c
	SET status='PROCESSING', "updatedAt"=now()
	FROM claimed cl
	WHERE c.id = cl.id
	RETURNING c.id, c."organizationId", c."scheduledFor",
		NOT EXISTS (SELECT 1 FROM workspace_deletion w WHERE w."organizationId"=c."organizationId" AND w.status <> 'CANCELLED')`)
	if err != nil {
		return 0, err
	}
	var claimed []claimedComm
	for rows.Next() {
		var item claimedComm
		if err := rows.Scan(&item.id, &item.org, &item.scheduledAt, &item.operational); err != nil {
			rows.Close()
			return 0, err
		}
		claimed = append(claimed, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if len(claimed) == 0 {
		return 0, nil
	}
	sort.Slice(claimed, func(i, j int) bool {
		if !claimed[i].scheduledAt.Equal(claimed[j].scheduledAt) {
			return claimed[i].scheduledAt.Before(claimed[j].scheduledAt)
		}
		return claimed[i].id < claimed[j].id
	})
	var toCancel []claimedComm
	toDeliver := make([]claimedComm, 0, len(claimed))
	for _, item := range claimed {
		if !item.operational {
			toCancel = append(toCancel, item)
		} else {
			toDeliver = append(toDeliver, item)
		}
	}
	if len(toCancel) > 0 {
		cancelIDs := make([]string, len(toCancel))
		audits := make([]auditEntry, len(toCancel))
		for i, item := range toCancel {
			cancelIDs[i] = item.id
			audits[i] = auditEntry{
				org:        item.org,
				action:     "communication.cancelled",
				entityType: "customer_communication",
				entityID:   item.id,
				outcome:    "SUCCEEDED",
			}
		}
		err = transaction(ctx, s.DB, func(tx *sql.Tx) error {
			if _, e := tx.ExecContext(ctx, `UPDATE customer_communication SET status='CANCELLED',"updatedAt"=now() WHERE id = ANY($1::text[])`, pgTextArray(cancelIDs)); e != nil {
				return e
			}
			return auditBatch(ctx, tx, audits)
		})
		if err != nil {
			return 0, err
		}
	}
	total := 0
	for idx, item := range toDeliver {
		if !time.Now().Before(runDeadline) {
			releaseIDs := make([]string, len(toDeliver)-idx)
			for j, rem := range toDeliver[idx:] {
				releaseIDs[j] = rem.id
			}
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_, _ = s.DB.ExecContext(releaseCtx, `UPDATE customer_communication SET status='SCHEDULED',"updatedAt"=now() WHERE id = ANY($1::text[]) AND status='PROCESSING'`, pgTextArray(releaseIDs))
			cancel()
			break
		}
		delivered, e := s.deliverCommunication(ctx, item.id, item.org, runDeadline)
		total += delivered
		if e != nil {
			if idx+1 < len(toDeliver) {
				releaseIDs := make([]string, len(toDeliver)-idx-1)
				for j, rem := range toDeliver[idx+1:] {
					releaseIDs[j] = rem.id
				}
				releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				_, _ = s.DB.ExecContext(releaseCtx, `UPDATE customer_communication SET status='SCHEDULED',"updatedAt"=now() WHERE id = ANY($1::text[]) AND status='PROCESSING'`, pgTextArray(releaseIDs))
				cancel()
			}
			return total, e
		}
	}
	return total, nil
}

func (s *Store) flushDeliveredRecipients(org string, recipientIDs, providerIDs []string) error {
	if len(recipientIDs) == 0 {
		return nil
	}
	flushCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := s.DB.ExecContext(flushCtx,
		`UPDATE communication_recipient AS r SET "deliveredAt"=now(),"providerMessageId"=v.provider_id,"failureCode"=NULL
		 FROM (SELECT unnest($1::text[]) AS id, unnest($2::text[]) AS provider_id) AS v
		 WHERE r.id=v.id AND r."organizationId"=$3`,
		pgTextArray(recipientIDs), pgTextArray(providerIDs), org)
	return err
}

func (s *Store) deliverCommunication(ctx context.Context, id, org string, runDeadline time.Time) (int, error) {
	var msg Message
	msg.OrganizationID = org
	err := s.DB.QueryRowContext(ctx, `SELECT o.name,r.title,r."benefitStatement",d."bodyMarkdown",COALESCE(c."ctaUrl",'') FROM customer_communication c JOIN organization o ON o.id=c."organizationId" JOIN release_document d ON d.id=c."releaseDocumentId" AND d."organizationId"=c."organizationId" JOIN release r ON r.id=d."releaseId" AND r."organizationId"=c."organizationId" WHERE c.id=$1 AND c."organizationId"=$2`, id, org).Scan(&msg.Product, &msg.Title, &msg.Benefit, &msg.Body, &msg.CTA)
	if err != nil {
		return 0, err
	}
	// Seed the recipient snapshot once per communication. Multi-chunk sends
	// resume from undelivered rows and re-check subscriber consent on each chunk,
	// so repeating the full audience INSERT ... ON CONFLICT scan on every 500-item
	// chunk would be O(N^2).
	var seeded bool
	if err = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM communication_recipient WHERE "customerCommunicationId"=$1 AND "organizationId"=$2)`, id, org).Scan(&seeded); err != nil {
		return 0, err
	}
	if !seeded {
		// gen_random_uuid generates IDs only; Prisma cuid fields accept arbitrary strings.
		_, err = s.DB.ExecContext(ctx, `INSERT INTO communication_recipient (id,"organizationId","customerCommunicationId","subscriberId",email) SELECT gen_random_uuid()::text,$1,$2,id,email FROM audience_subscriber WHERE "organizationId"=$1 AND "unsubscribedAt" IS NULL AND "suppressedAt" IS NULL ON CONFLICT ("customerCommunicationId",email) DO NOTHING`, org, id)
		if err != nil {
			return 0, err
		}
	}
	attempt := cuid.New()
	var number int
	err = s.DB.QueryRowContext(ctx, `INSERT INTO communication_attempt (id,"organizationId","customerCommunicationId","attemptNumber") SELECT $1,$2,$3,COALESCE(MAX("attemptNumber"),0)+1 FROM communication_attempt WHERE "customerCommunicationId"=$3 RETURNING "attemptNumber"`, attempt, org, id).Scan(&number)
	if err != nil {
		return 0, err
	}

	// Burst of 1 with Wait on every send (including the first) sends the first
	// email immediately and spaces subsequent sends evenly at 1/limit.
	limiter := rate.NewLimiter(communicationRateLimit(), 1)
	delivered, failed, processed := 0, 0, 0
	unknown, exhausted, cancelled, budgetHit := false, false, false, false
	lastID := ""

	deliveredIDs := make([]string, 0, communicationFlushSize)
	providerIDs := make([]string, 0, communicationFlushSize)
	flush := func() error {
		if len(deliveredIDs) == 0 {
			return nil
		}
		err := s.flushDeliveredRecipients(org, deliveredIDs, providerIDs)
		deliveredIDs = deliveredIDs[:0]
		providerIDs = providerIDs[:0]
		return err
	}

	for !unknown && processed < communicationMaxPerRun && time.Now().Before(runDeadline) {
		ok, err := operational(ctx, s.DB, org)
		if err != nil {
			if ctx.Err() != nil {
				_ = flush()
				budgetHit = true
				break
			}
			_ = flush()
			return delivered, err
		}
		if !ok {
			cancelled = true
			break
		}
		chunkLimit := min(communicationChunkSize, communicationMaxPerRun-processed)
		rows, err := s.DB.QueryContext(ctx,
			`SELECT r.id,r.email FROM communication_recipient r
			 JOIN audience_subscriber a ON a.id=r."subscriberId" AND a."organizationId"=r."organizationId" AND a.email=r.email
			 WHERE r."customerCommunicationId"=$1 AND r."organizationId"=$2 AND r."deliveredAt" IS NULL
			   AND a."unsubscribedAt" IS NULL AND a."suppressedAt" IS NULL AND r.id>$3
			 ORDER BY r.id LIMIT $4`,
			id, org, lastID, chunkLimit)
		if err != nil {
			if ctx.Err() != nil {
				_ = flush()
				budgetHit = true
				break
			}
			_ = flush()
			return delivered, err
		}
		chunk := make([][2]string, 0, chunkLimit)
		for rows.Next() {
			var v [2]string
			if err = rows.Scan(&v[0], &v[1]); err != nil {
				rows.Close()
				_ = flush()
				return delivered, err
			}
			chunk = append(chunk, v)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			if ctx.Err() != nil {
				_ = flush()
				budgetHit = true
				break
			}
			_ = flush()
			return delivered, err
		}
		if len(chunk) == 0 {
			exhausted = true
			break
		}
		for _, r := range chunk {
			if !time.Now().Before(runDeadline) {
				budgetHit = true
				break
			}
			if err := limiter.Wait(ctx); err != nil {
				if ctx.Err() != nil {
					budgetHit = true
					break
				}
				_ = flush()
				return delivered, err
			}
			lastID = r[0]
			processed++
			msg.RecipientID = r[0]
			msg.Email = r[1]
			providerID, rejected, sendErr := s.Mail.Send(ctx, msg)
			if sendErr == nil {
				deliveredIDs = append(deliveredIDs, r[0])
				providerIDs = append(providerIDs, providerID)
				delivered++
				if ctx.Err() != nil {
					budgetHit = true
					break
				}
				if len(deliveredIDs) >= communicationFlushSize {
					if err := flush(); err != nil {
						return delivered, err
					}
				}
			} else {
				if ctx.Err() != nil {
					_ = flush()
					return delivered, ctx.Err()
				}
				if err := flush(); err != nil {
					return delivered, err
				}
				code := "PROVIDER_REJECTED"
				if !rejected {
					code = "UNKNOWN_DELIVERY"
					unknown = true
				}
				failed++
				if _, err = s.DB.ExecContext(ctx, `UPDATE communication_recipient SET "failureCode"=$2 WHERE id=$1 AND "organizationId"=$3`, r[0], code, org); err != nil {
					return delivered, err
				}
				if unknown {
					break
				}
			}
		}
		if err := flush(); err != nil {
			return delivered, err
		}
		if budgetHit {
			break
		}
		// Heartbeat updatedAt so recovery never mistakes a large active send for a stalled one.
		if _, err := s.DB.ExecContext(ctx, `UPDATE customer_communication SET "updatedAt"=now() WHERE id=$1 AND "organizationId"=$2`, id, org); err != nil {
			if ctx.Err() != nil {
				budgetHit = true
				break
			}
			return delivered, err
		}
		if len(chunk) < chunkLimit && !budgetHit && !unknown && !cancelled {
			exhausted = true
			break
		}
	}

	commitCtx := ctx
	var commitCancel context.CancelFunc
	if ctx.Err() != nil {
		// Graceful shutdown outside an ambiguous send: persist checkpoint cleanly so
		// the next run resumes without triggering stale UNKNOWN_DELIVERY recovery.
		commitCtx, commitCancel = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer commitCancel()
	}

	moreRemaining := false
	if !exhausted && !unknown && !cancelled && failed == 0 {
		if err := s.DB.QueryRowContext(commitCtx,
			`SELECT EXISTS(SELECT 1 FROM communication_recipient r
			 JOIN audience_subscriber a ON a.id=r."subscriberId" AND a."organizationId"=r."organizationId" AND a.email=r.email
			 WHERE r."customerCommunicationId"=$1 AND r."organizationId"=$2 AND r."deliveredAt" IS NULL
			   AND a."unsubscribedAt" IS NULL AND a."suppressedAt" IS NULL)`,
			id, org).Scan(&moreRemaining); err != nil {
			return delivered, err
		}
	}

	status, outcome, action := "DELIVERED", "SUCCEEDED", "communication.delivered"
	if moreRemaining {
		// Checkpoint partial progress cleanly; the next scheduled run resumes from undelivered rows.
		status = "SCHEDULED"
		outcome = "SUCCEEDED"
		action = "communication.chunk_delivered"
	}
	if failed > 0 {
		var priorFailed int
		if err := s.DB.QueryRowContext(commitCtx, `SELECT COUNT(*) FROM communication_attempt WHERE "customerCommunicationId"=$1 AND "organizationId"=$2 AND outcome='FAILED'`, id, org).Scan(&priorFailed); err != nil {
			return delivered, err
		}
		status = "SCHEDULED"
		outcome = "FAILED"
		action = "communication.partially_failed"
		if priorFailed+1 >= 3 {
			status = "FAILED"
		}
	}
	if unknown {
		status = "FAILED"
		outcome = "FAILED"
		action = "communication.delivery_recovery_required"
	}
	if cancelled {
		// Workspace deletion always cancels remaining delivery.
		status = "CANCELLED"
		outcome = "SUCCEEDED"
		action = "communication.cancelled"
	}
	err = transaction(commitCtx, s.DB, func(tx *sql.Tx) error {
		code := ""
		if unknown && !cancelled {
			code = "UNKNOWN_DELIVERY"
		}
		if _, e := tx.ExecContext(commitCtx, `UPDATE communication_attempt SET "completedAt"=now(),outcome=$2::"AttemptOutcome","failureCode"=NULLIF($3,'') WHERE id=$1`, attempt, outcome, code); e != nil {
			return e
		}
		if _, e := tx.ExecContext(commitCtx, `UPDATE customer_communication SET status=$2::"CustomerCommunicationStatus","updatedAt"=now() WHERE id=$1 AND "organizationId"=$3`, id, status, org); e != nil {
			return e
		}
		return audit(commitCtx, tx, org, action, "customer_communication", id, outcome, map[string]any{"attemptNumber": number, "delivered": delivered, "failed": failed, "failureCode": code, "remaining": moreRemaining})
	})
	if err != nil {
		return delivered, err
	}
	return delivered, ctx.Err()
}
