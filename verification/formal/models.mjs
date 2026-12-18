// Executable explicit-state models corresponding 1-to-1 with verification/specs/*.tla.
// Explored exhaustively via BFS by verification/formal/model-checker.mjs.

/** @typedef {{ name: string, next: Record<string, unknown> }} Transition */
/** @typedef {{ id: string, tlaFile: string, bounds: Record<string, unknown>, assumptions: string[], init: () => Record<string, unknown>, actions: (state: Record<string, unknown>) => Transition[], stateInvariants: Record<string, (s: Record<string, unknown>) => boolean>, transitionInvariants: Record<string, (prev: Record<string, unknown>, next: Record<string, unknown>, action: string) => boolean>, defective?: { id: string, tlaFile: string, expectedViolatedInvariant: string, extraActions: (state: Record<string, unknown>) => Transition[] } }} FormalModel */

/** @type {FormalModel[]} */
export const FORMAL_MODELS = [
  {
    id: 'ScheduledPostLifecycle',
    tlaFile: 'verification/specs/ScheduledPostLifecycle.tla',
    bounds: { MaxAttempts: 3 },
    assumptions: [
      'Provider outcomes are modeled nondeterministically as Published, Retry429, DefiniteFail, or Ambiguous.',
      'LateWindowExpired models wall-clock passing ScheduledFor + LatePublicationWindow (1 hour).',
      'Stalled workflow crash is modeled nondeterministically from PROCESSING before or after attempt open.',
      'Database CAS predicates (WHERE status = SCHEDULED / PROCESSING) execute atomically.',
    ],
    init: () => ({
      status: 'SCHEDULED',
      attempts: 0,
      openAttempt: false,
      hasReceipt: false,
      lateWindowExpired: false,
      reconciled: 'NONE',
      providerPublishes: 0,
    }),
    actions: (s) => {
      const MaxAttempts = 3
      const out = []
      if (s.status === 'SCHEDULED' && !s.lateWindowExpired) {
        out.push({ name: 'PassLateWindow', next: { ...s, lateWindowExpired: true } })
      }
      if (s.status === 'SCHEDULED') {
        out.push({ name: 'Claim', next: { ...s, status: 'PROCESSING' } })
        out.push({ name: 'UserCancel', next: { ...s, status: 'CANCELLED' } })
      }
      if (s.status === 'PROCESSING' && !s.openAttempt && s.lateWindowExpired) {
        out.push({ name: 'FailMissedWindow', next: { ...s, status: 'FAILED' } })
      }
      if (s.status === 'PROCESSING' && !s.openAttempt) {
        out.push({ name: 'CancelIneligible', next: { ...s, status: 'CANCELLED' } })
        out.push({ name: 'ReleaseStalledNoAttempt', next: { ...s, status: 'SCHEDULED' } })
      }
      if (s.status === 'PROCESSING' && !s.openAttempt && !s.lateWindowExpired && s.attempts < MaxAttempts) {
        out.push({
          name: 'BeginAttempt',
          next: { ...s, openAttempt: true, attempts: s.attempts + 1 },
        })
      }
      if (s.status === 'PROCESSING' && s.openAttempt) {
        out.push({
          name: 'SubmitSuccess',
          next: {
            ...s,
            status: 'PUBLISHED',
            openAttempt: false,
            hasReceipt: true,
            providerPublishes: s.providerPublishes + 1,
          },
        })
        if (s.attempts < MaxAttempts) {
          out.push({
            name: 'SubmitRetry429',
            next: { ...s, status: 'SCHEDULED', openAttempt: false },
          })
        }
        out.push({
          name: 'SubmitDefiniteFail',
          next: { ...s, status: 'FAILED', openAttempt: false },
        })
        out.push({
          name: 'SubmitAmbiguous',
          next: {
            ...s,
            status: 'UNKNOWN_DELIVERY',
            openAttempt: false,
            providerPublishes: s.providerPublishes + 1,
          },
        })
        out.push({
          name: 'ReleaseStalledOpenAttempt',
          next: { ...s, status: 'UNKNOWN_DELIVERY', openAttempt: false },
        })
      }
      if (s.status === 'UNKNOWN_DELIVERY') {
        out.push({
          name: 'ReconcileLive',
          next: { ...s, status: 'PUBLISHED', hasReceipt: true, reconciled: 'LIVE' },
        })
        out.push({
          name: 'ReconcileNotLive',
          next: { ...s, status: 'FAILED', reconciled: 'NOT_LIVE' },
        })
      }
      return out
    },
    stateInvariants: {
      PublishedRequiresReceipt: (s) => s.status !== 'PUBLISHED' || s.hasReceipt === true,
      NoOpenAttemptOutsideProcessing: (s) => !s.openAttempt || s.status === 'PROCESSING',
      BoundedAttempts: (s) => s.attempts >= 0 && s.attempts <= 3,
      NoDoubleProviderSendOnSuccess: (s) =>
        !(s.status === 'PUBLISHED' && s.reconciled === 'NONE') || s.providerPublishes === 1,
      NoSendWhenLateWindowExpired: (s) => !s.openAttempt || !s.lateWindowExpired,
    },
    transitionInvariants: {
      NoAutoRetryFromUnknownDelivery: (prev, next) =>
        !(prev.status === 'UNKNOWN_DELIVERY' && (next.status === 'SCHEDULED' || next.status === 'PROCESSING')),
      TerminalMonotonicity: (prev, next) =>
        !((prev.status === 'PUBLISHED' || prev.status === 'CANCELLED') && next.status !== prev.status),
      NoCancelDuringProcessing: (prev, next, action) =>
        !(prev.status === 'PROCESSING' && action === 'UserCancel'),
    },
    defective: {
      id: 'ScheduledPostLifecycleDefective',
      tlaFile: 'verification/specs/ScheduledPostLifecycleDefective.tla',
      expectedViolatedInvariant: 'NoAutoRetryFromUnknownDelivery',
      extraActions: (s) =>
        s.status === 'UNKNOWN_DELIVERY'
          ? [{ name: 'AutoRetryUnknownDelivery', next: { ...s, status: 'SCHEDULED' } }]
          : [],
    },
  },
  {
    id: 'CampaignApprovalLifecycle',
    tlaFile: 'verification/specs/CampaignApprovalLifecycle.tla',
    bounds: { MaxVersions: 3 },
    assumptions: [
      'Models one campaign with one representative CampaignPost across up to 3 copy revisions.',
      'Approval decisions require an authenticated human session; API keys may only submit drafts.',
      'Archived campaigns forbid post edits, submissions, approvals, and scheduling.',
    ],
    init: () => ({
      campaignStatus: 'DRAFT',
      postStatus: 'DRAFT',
      copyVersion: 1,
      approvedVersion: 0,
      approvedByHuman: false,
    }),
    actions: (s) => {
      const MaxVersions = 3
      const out = []
      if (s.campaignStatus !== 'ARCHIVED') {
        if (s.postStatus === 'DRAFT' || s.postStatus === 'NEEDS_CHANGES') {
          out.push({ name: 'SubmitPost', next: { ...s, postStatus: 'READY_FOR_REVIEW' } })
        }
        if (s.postStatus === 'READY_FOR_REVIEW') {
          out.push({
            name: 'ApprovePostHuman',
            next: {
              ...s,
              postStatus: 'APPROVED',
              approvedVersion: s.copyVersion,
              approvedByHuman: true,
            },
          })
          out.push({
            name: 'RejectPostHuman',
            next: { ...s, postStatus: 'REJECTED', approvedVersion: 0, approvedByHuman: false },
          })
          out.push({
            name: 'RequestChangesHuman',
            next: { ...s, postStatus: 'NEEDS_CHANGES', approvedVersion: 0, approvedByHuman: false },
          })
        }
        if (
          ['DRAFT', 'READY_FOR_REVIEW', 'APPROVED', 'REJECTED', 'NEEDS_CHANGES'].includes(s.postStatus) &&
          s.copyVersion < MaxVersions
        ) {
          out.push({
            name: 'EditPostCopy',
            next: {
              ...s,
              copyVersion: s.copyVersion + 1,
              postStatus: 'DRAFT',
              approvedVersion: 0,
              approvedByHuman: false,
            },
          })
        }
        if (s.postStatus === 'APPROVED' && s.approvedVersion === s.copyVersion && s.approvedByHuman) {
          out.push({ name: 'SchedulePost', next: { ...s, postStatus: 'SCHEDULED' } })
        }
        out.push({ name: 'ArchiveCampaign', next: { ...s, campaignStatus: 'ARCHIVED' } })
      } else {
        out.push({ name: 'RestoreCampaign', next: { ...s, campaignStatus: 'DRAFT' } })
      }
      if (s.postStatus === 'SCHEDULED') {
        out.push({ name: 'PublishPost', next: { ...s, postStatus: 'PUBLISHED' } })
      }
      return out
    },
    stateInvariants: {
      ApprovedRequiresMatchingCopyAndHuman: (s) =>
        !['APPROVED', 'SCHEDULED', 'PUBLISHED'].includes(s.postStatus) ||
        (s.approvedVersion === s.copyVersion && s.approvedByHuman === true),
      DraftHasNoStaleApproval: (s) =>
        s.postStatus !== 'DRAFT' || (s.approvedVersion === 0 && s.approvedByHuman === false),
      ReadyForReviewHasNoOldApproval: (s) =>
        s.postStatus !== 'READY_FOR_REVIEW' || s.approvedVersion === 0,
    },
    transitionInvariants: {
      NoInPlaceCopyMutationDuringReview: (prev, next) =>
        !(prev.postStatus === 'READY_FOR_REVIEW' && next.copyVersion > prev.copyVersion && next.postStatus === 'READY_FOR_REVIEW'),
      PublishedIsImmutable: (prev, next) =>
        !(prev.postStatus === 'PUBLISHED' && (next.postStatus !== 'PUBLISHED' || next.copyVersion !== prev.copyVersion)),
    },
    defective: {
      id: 'CampaignApprovalLifecycleDefective',
      tlaFile: 'verification/specs/CampaignApprovalLifecycleDefective.tla',
      expectedViolatedInvariant: 'ApprovedRequiresMatchingCopyAndHuman',
      extraActions: (s) =>
        s.campaignStatus !== 'ARCHIVED' && s.postStatus === 'DRAFT'
          ? [{ name: 'DefectiveScheduleUnapproved', next: { ...s, postStatus: 'SCHEDULED' } }]
          : [],
    },
  },
  {
    id: 'BillingEntitlementSync',
    tlaFile: 'verification/specs/BillingEntitlementSync.tla',
    bounds: { MaxEvents: 2, PackSize: 2, MaxQuotaUsed: 2 },
    assumptions: [
      'Up to 2 distinct Stripe events and 2 distinct credit pack references may arrive in any order and replay arbitrarily.',
      'billing_entitlement_event enforces unique (provider, eventId) and workspace_credit_grant enforces unique (provider, reference).',
      'Monthly quota refund closures are guarded by sync.Once.',
    ],
    init: () => ({
      plan: 'free',
      version: 0,
      seenEvents: '',
      seenCreditRefs: '',
      totalGranted: 0,
      totalDrawn: 0,
      remaining: 0,
      quotaUsed: 0,
      pendingRefund: false,
      refundedOnce: false,
    }),
    actions: (s) => {
      const out = []
      const seenEv = new Set(s.seenEvents ? s.seenEvents.split(',') : [])
      const seenRef = new Set(s.seenCreditRefs ? s.seenCreditRefs.split(',') : [])
      for (const ev of ['e1', 'e2']) {
        if (!seenEv.has(ev)) {
          for (const plan of ['free', 'pro', 'business']) {
            const nextSeen = [...seenEv, ev].sort().join(',')
            out.push({
              name: `SyncNewEvent(${ev},${plan})`,
              next: { ...s, plan, version: s.version + 1, seenEvents: nextSeen },
            })
          }
        } else {
          out.push({ name: `ReplayEvent(${ev})`, next: { ...s } })
        }
      }
      for (const ref of ['r1', 'r2']) {
        if (!seenRef.has(ref)) {
          const nextRefs = [...seenRef, ref].sort().join(',')
          out.push({
            name: `GrantCredits(${ref})`,
            next: {
              ...s,
              seenCreditRefs: nextRefs,
              totalGranted: s.totalGranted + 2,
              remaining: s.remaining + 2,
            },
          })
        } else {
          out.push({ name: `ReplayGrant(${ref})`, next: { ...s } })
        }
      }
      if (s.remaining >= 1) {
        out.push({
          name: 'DrawCredit',
          next: { ...s, remaining: s.remaining - 1, totalDrawn: s.totalDrawn + 1 },
        })
      }
      if (!s.pendingRefund && s.quotaUsed < 2) {
        out.push({
          name: 'ChargeQuota',
          next: { ...s, quotaUsed: s.quotaUsed + 1, pendingRefund: true, refundedOnce: false },
        })
      }
      if (s.pendingRefund) {
        out.push({ name: 'CommitQuota', next: { ...s, pendingRefund: false, refundedOnce: false } })
        if (s.quotaUsed >= 1) {
          out.push({
            name: 'RefundQuotaOnce',
            next: { ...s, quotaUsed: s.quotaUsed - 1, pendingRefund: false, refundedOnce: true },
          })
        }
      }
      return out
    },
    stateInvariants: {
      CreditAccountingConservation: (s) => s.remaining === s.totalGranted - s.totalDrawn,
      CreditNonNegativeAndBounded: (s) => s.remaining >= 0 && s.remaining <= s.totalGranted,
      VersionMatchesUniqueEvents: (s) => {
        const count = s.seenEvents ? s.seenEvents.split(',').length : 0
        return s.version === count
      },
      QuotaNonNegative: (s) => s.quotaUsed >= 0,
    },
    transitionInvariants: {
      IdempotentReplayChangesNothing: (prev, next, action) =>
        !action.startsWith('Replay') || JSON.stringify(prev) === JSON.stringify(next),
    },
    defective: {
      id: 'BillingEntitlementSyncDefective',
      tlaFile: 'verification/specs/BillingEntitlementSyncDefective.tla',
      expectedViolatedInvariant: 'QuotaNonNegative',
      extraActions: (s) =>
        s.refundedOnce
          ? [{ name: 'DefectiveDoubleRefund', next: { ...s, quotaUsed: s.quotaUsed - 1 } }]
          : [],
    },
  },
  {
    id: 'WorkspaceDeletionAndOAuth',
    tlaFile: 'verification/specs/WorkspaceDeletionAndOAuth.tla',
    bounds: { Workspaces: 1, Codes: 1 },
    assumptions: [
      'Models one workspace deletion record and one pending AgentAuthorization PKCE consent code.',
      'Workspace deletion row is locked FOR UPDATE during RequestDeletion, CancelDeletion, and BeginPurge.',
      'MaintenancePurgeRetry models maintenance/workspaces.go:35 retrying a timed-out/failed PROCESSING purge back to PENDING.',
      'OAuth code exchange checks member role IN (owner, admin) FOR SHARE, workspace_deletion status <> CANCELLED FOR SHARE, and atomically claims exchangedAt IS NULL.',
    ],
    init: () => ({
      deletionStatus: 'NONE',
      consenterRole: 'admin',
      oauthCodeState: 'ISSUED',
      mintedKeyEnabled: 'NONE',
    }),
    actions: (s) => {
      const out = []
      if (s.deletionStatus === 'NONE' || s.deletionStatus === 'CANCELLED') {
        out.push({ name: 'RequestDeletion', next: { ...s, deletionStatus: 'PENDING' } })
      }
      if (s.deletionStatus === 'PENDING') {
        out.push({ name: 'CancelDeletion', next: { ...s, deletionStatus: 'CANCELLED' } })
        out.push({ name: 'BeginPurge', next: { ...s, deletionStatus: 'PROCESSING' } })
      }
      if (s.deletionStatus === 'PROCESSING') {
        out.push({ name: 'FinishPurge', next: { ...s, deletionStatus: 'PURGED' } })
        out.push({ name: 'MaintenancePurgeRetry', next: { ...s, deletionStatus: 'PENDING' } })
      }
      if (s.consenterRole === 'owner' || s.consenterRole === 'admin') {
        out.push({ name: 'DemoteConsenterToViewer', next: { ...s, consenterRole: 'viewer' } })
        out.push({ name: 'RemoveConsenter', next: { ...s, consenterRole: 'removed' } })
      }
      if (
        s.oauthCodeState === 'ISSUED' &&
        (s.consenterRole === 'owner' || s.consenterRole === 'admin') &&
        (s.deletionStatus === 'NONE' || s.deletionStatus === 'CANCELLED')
      ) {
        out.push({
          name: 'ExchangeOAuthCode',
          next: { ...s, oauthCodeState: 'EXCHANGED', mintedKeyEnabled: 'ENABLED' },
        })
      }
      if (s.oauthCodeState === 'EXCHANGED') {
        out.push({
          name: 'ReplayOAuthCode',
          next: { ...s, oauthCodeState: 'REPLAYED', mintedKeyEnabled: 'DISABLED' },
        })
      }
      return out
    },
    stateInvariants: {
      ReplayedCodeDisablesMintedKey: (s) =>
        s.oauthCodeState !== 'REPLAYED' || s.mintedKeyEnabled === 'DISABLED',
      ActiveKeyRequiresExchange: (s) =>
        s.mintedKeyEnabled !== 'ENABLED' || s.oauthCodeState === 'EXCHANGED',
    },
    transitionInvariants: {
      PurgedIrreversible: (prev, next) =>
        !(prev.deletionStatus === 'PURGED' && next.deletionStatus !== 'PURGED'),
      NoUserOverwriteProcessing: (prev, next, action) =>
        !(
          (prev.deletionStatus === 'PROCESSING' || prev.deletionStatus === 'PURGED') &&
          action !== 'FinishPurge' &&
          action !== 'MaintenancePurgeRetry' &&
          next.deletionStatus !== prev.deletionStatus
        ),
      NoKeyForDemotedConsenter: (prev, next, action) =>
        !(
          action === 'ExchangeOAuthCode' &&
          ((prev.consenterRole !== 'owner' && prev.consenterRole !== 'admin') ||
            (prev.deletionStatus !== 'NONE' && prev.deletionStatus !== 'CANCELLED'))
        ),
    },
    defective: {
      id: 'WorkspaceDeletionAndOAuthDefective',
      tlaFile: 'verification/specs/WorkspaceDeletionAndOAuthDefective.tla',
      expectedViolatedInvariant: 'NoUserOverwriteProcessing',
      extraActions: (s) =>
        s.deletionStatus === 'PROCESSING'
          ? [{ name: 'DefectiveUserRequestOverwritesProcessing', next: { ...s, deletionStatus: 'PENDING' } }]
          : [],
    },
  },
  {
    id: 'LinkedQuoteLifecycle',
    tlaFile: 'verification/specs/LinkedQuoteLifecycle.tla',
    bounds: { Confirmations: 1, Delays: 2, PublicationTimes: 3, ReviewTimes: 6 },
    assumptions: [
      'One immutable confirmation identifies a quote on one source account.',
      'A provider receipt can release a child atomically. A recovered or legacy source requires a separate confirmation.',
      'Only a new confirmation may release an overdue quote immediately.',
      'The child claim and cancellation serialize through a conditional write.',
    ],
    init: () => ({ root: 'DRAFT', quote: 'NEW', delay: 0, published: 0, due: 0, children: 0, reviewed: 0, removed: false }),
    actions: (s) => {
      const out = []
      if (s.quote === 'NEW') {
        for (const delay of [1, 2]) {
          out.push({ name: 'Confirm', next: { ...s, quote: 'PENDING', delay } })
          out.push({ name: 'Legacy', next: { ...s, root: 'SCHEDULED', quote: 'LEGACY', delay } })
        }
      }
      if (s.quote === 'PENDING' && ['DRAFT', 'SCHEDULED'].includes(s.root)) {
        for (const root of ['DRAFT', 'SCHEDULED']) out.push({ name: 'Plan', next: { ...s, root } })
        if (s.root === 'DRAFT') out.push({ name: 'Detach', next: { ...s, root: 'DELETED', quote: 'DETACHED' } })
        else out.push({ name: 'Ambiguous', next: { ...s, root: 'UNKNOWN' } })
      }
      if (['SCHEDULED', 'UNKNOWN'].includes(s.root) && ['PENDING', 'LEGACY', 'CANCELLED'].includes(s.quote)) {
        for (const published of [1, 2, 3]) {
          const live = { ...s, root: 'PUBLISHED', published }
          if (s.quote === 'CANCELLED') {
            out.push({ name: 'Receipt', next: live })
            continue
          }
          out.push({ name: 'Receipt', next: { ...live, quote: 'REVIEW' } })
          if (s.root === 'UNKNOWN' || s.quote === 'LEGACY') continue
          out.push({ name: 'Receipt', next: { ...live, quote: 'FAILED' } })
          out.push({
            name: 'Receipt',
            next: { ...live, quote: 'SCHEDULED', due: published + s.delay, children: s.children + 1 },
          })
        }
      }
      if (s.root === 'PUBLISHED' && !s.removed) {
        const quote = ['REVIEW', 'SCHEDULED'].includes(s.quote) ? 'CANCELLED' : s.quote
        out.push({ name: 'DeleteSource', next: { ...s, removed: true, quote } })
        if (s.quote === 'REVIEW') {
          for (let reviewed = s.published; reviewed <= 6; reviewed++) {
            const due = Math.max(s.published + s.delay, reviewed)
            out.push({ name: 'Reconfirm', next: { ...s, reviewed, due, quote: 'SCHEDULED', children: s.children + 1 } })
          }
        }
      }
      if (['PENDING', 'LEGACY', 'SCHEDULED', 'REVIEW', 'FAILED'].includes(s.quote)) {
        out.push({ name: 'Remove', next: { ...s, quote: 'CANCELLED' } })
      }
      if (s.quote === 'SCHEDULED') out.push({ name: 'Claim', next: { ...s, quote: 'PROCESSING' } })
      if (s.quote === 'PROCESSING') {
        out.push({ name: 'RecoverUnsent', next: { ...s, quote: s.removed ? 'CANCELLED' : 'SCHEDULED' } })
        for (const quote of ['PUBLISHED', 'FAILED', 'UNKNOWN']) out.push({ name: 'Finish', next: { ...s, quote } })
      }
      if (s.quote === 'UNKNOWN') {
        for (const quote of ['PUBLISHED', 'FAILED']) out.push({ name: 'CheckChild', next: { ...s, quote } })
      }
      if (!s.removed && s.children === 1 && s.quote === 'FAILED') {
        out.push({ name: 'RetryChild', next: { ...s, quote: 'SCHEDULED' } })
      }
      return out
    },
    stateInvariants: {
      ReceiptBeforeChild: (s) =>
        s.children === 0 || (s.root === 'PUBLISHED' && s.published > 0 && s.due === Math.max(s.published + s.delay, s.reviewed)),
      RemovedSourceStopsQueue: (s) => !s.removed || !['PENDING', 'LEGACY', 'REVIEW', 'SCHEDULED'].includes(s.quote),
      AtMostOneChild: (s) => s.children <= 1,
      NoDetachedSend: (s) => s.root !== 'DELETED' || (s.quote === 'DETACHED' && s.children === 0),
    },
    transitionInvariants: {
      ReviewIsExplicit: (prev, next) =>
        prev.reviewed === next.reviewed || (prev.quote === 'REVIEW' && !prev.removed && next.reviewed >= prev.published),
      RecoveryNeedsReview: (prev, next) => prev.root !== 'UNKNOWN' || next.root !== 'PUBLISHED' || next.children === prev.children,
      LegacyNeedsReview: (prev, next) =>
        prev.quote !== 'LEGACY' || (next.children === 0 && ['LEGACY', 'REVIEW', 'CANCELLED'].includes(next.quote)),
      NoBlindRetry: (prev, next) => prev.quote !== 'UNKNOWN' || next.quote !== 'SCHEDULED',
      RemovalIsFinal: (prev, next) => prev.quote !== 'CANCELLED' || next.quote === 'CANCELLED',
    },
    defective: {
      id: 'LinkedQuoteLifecycleDefective',
      tlaFile: 'verification/specs/LinkedQuoteLifecycleDefective.tla',
      expectedViolatedInvariant: 'ReceiptBeforeChild',
      extraActions: (s) =>
        s.root === 'UNKNOWN' && s.quote === 'PENDING'
          ? [{ name: 'AssumeLive', next: { ...s, quote: 'SCHEDULED', due: 2, children: s.children + 1 } }]
          : [],
    },
  },
]
