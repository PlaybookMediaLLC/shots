---- MODULE LinkedQuoteLifecycle ----
EXTENDS Naturals

\* One immutable confirmation on one source account. Times use abstract slots.
VARIABLES root, quote, delay, published, due, children, reviewed, removed
vars == <<root, quote, delay, published, due, children, reviewed, removed>>

Init == /\ root = "DRAFT" /\ quote = "NEW" /\ delay = 0
        /\ published = 0 /\ due = 0 /\ children = 0 /\ reviewed = 0 /\ removed = FALSE

Confirm == /\ quote = "NEW" /\ quote' = "PENDING" /\ delay' \in 1..2
           /\ UNCHANGED <<root, published, due, children, reviewed, removed>>

\* A pre-upgrade row or an old API insert has no confirmed author.
Legacy == /\ quote = "NEW" /\ quote' = "LEGACY" /\ delay' \in 1..2
          /\ root' = "SCHEDULED"
          /\ UNCHANGED <<published, due, children, reviewed, removed>>

Plan == /\ root \in {"DRAFT", "SCHEDULED"} /\ quote = "PENDING"
        /\ root' \in {"DRAFT", "SCHEDULED"}
        /\ UNCHANGED <<quote, delay, published, due, children, reviewed, removed>>

Ambiguous == /\ root = "SCHEDULED" /\ quote = "PENDING"
             /\ root' = "UNKNOWN"
             /\ UNCHANGED <<quote, delay, published, due, children, reviewed, removed>>

\* A provider receipt can release a confirmed child in the same transaction.
\* A human recovery records the source but holds the child for separate review.
Receipt == /\ root \in {"SCHEDULED", "UNKNOWN"}
           /\ quote \in {"PENDING", "LEGACY", "CANCELLED"}
           /\ published' \in 1..3 /\ root' = "PUBLISHED"
           /\ quote' \in (IF quote = "CANCELLED" THEN {"CANCELLED"}
                          ELSE IF root = "UNKNOWN" \/ quote = "LEGACY" THEN {"REVIEW"}
                          ELSE {"SCHEDULED", "FAILED", "REVIEW"})
           /\ IF quote' = "SCHEDULED"
                 THEN /\ due' = published' + delay /\ children' = children + 1
                 ELSE UNCHANGED <<due, children>>
           /\ UNCHANGED <<delay, reviewed, removed>>

\* Only an authorized publisher reviewing the exact receipt can release
\* a recovered link or a legacy link without an identified author.
Reconfirm == /\ root = "PUBLISHED" /\ quote = "REVIEW" /\ ~removed
             /\ quote' = "SCHEDULED" /\ children' = children + 1
             /\ reviewed' \in published..6
             /\ due' = IF reviewed' > published + delay THEN reviewed' ELSE published + delay
             /\ UNCHANGED <<root, delay, published, removed>>

DeleteSource == /\ root = "PUBLISHED" /\ ~removed /\ removed' = TRUE
                /\ quote' = IF quote \in {"REVIEW", "SCHEDULED"} THEN "CANCELLED" ELSE quote
                /\ UNCHANGED <<root, delay, published, due, children, reviewed>>

\* Account revocation also ends consent for a previously failed delivery.
Remove == /\ quote \in {"PENDING", "LEGACY", "SCHEDULED", "REVIEW", "FAILED"}
          /\ quote' = "CANCELLED"
          /\ UNCHANGED <<root, delay, published, due, children, reviewed, removed>>

Detach == /\ root = "DRAFT" /\ quote = "PENDING"
          /\ root' = "DELETED" /\ quote' = "DETACHED"
          /\ UNCHANGED <<delay, published, due, children, reviewed, removed>>

Claim == /\ quote = "SCHEDULED" /\ quote' = "PROCESSING"
         /\ UNCHANGED <<root, delay, published, due, children, reviewed, removed>>

\* A pre-send stall or an explicit rejection is safe to release. An open
\* attempt takes Finish to UNKNOWN and cannot use this transition.
RecoverUnsent == /\ quote = "PROCESSING"
                 /\ quote' = IF removed THEN "CANCELLED" ELSE "SCHEDULED"
                 /\ UNCHANGED <<root, delay, published, due, children, reviewed, removed>>

Finish == /\ quote = "PROCESSING" /\ quote' \in {"PUBLISHED", "FAILED", "UNKNOWN"}
          /\ UNCHANGED <<root, delay, published, due, children, reviewed, removed>>

CheckChild == /\ quote = "UNKNOWN" /\ quote' \in {"PUBLISHED", "FAILED"}
              /\ UNCHANGED <<root, delay, published, due, children, reviewed, removed>>

\* An explicit retry replaces a known failed attempt of this logical child.
RetryChild == /\ ~removed /\ children = 1 /\ quote = "FAILED" /\ quote' = "SCHEDULED"
              /\ UNCHANGED <<root, delay, published, due, children, reviewed, removed>>

Next == Confirm \/ Legacy \/ Plan \/ Ambiguous \/ Receipt \/ Reconfirm \/ Remove \/ Detach
        \/ DeleteSource \/ Claim \/ RecoverUnsent \/ Finish \/ CheckChild \/ RetryChild
Spec == Init /\ [][Next]_vars
ReceiptBeforeChild == children = 0 \/ (root = "PUBLISHED" /\ published > 0 /\ due = (IF reviewed > published + delay THEN reviewed ELSE published + delay))
RemovedSourceStopsQueue == ~removed \/ quote \notin {"PENDING", "LEGACY", "REVIEW", "SCHEDULED"}
ReviewIsExplicit == [][reviewed' # reviewed => (quote = "REVIEW" /\ ~removed /\ reviewed' >= published)]_vars
AtMostOneChild == children <= 1
NoDetachedSend == root # "DELETED" \/ (quote = "DETACHED" /\ children = 0)
RecoveryNeedsReview == [][(root = "UNKNOWN" /\ root' = "PUBLISHED") => children' = children]_vars
LegacyNeedsReview == [][quote = "LEGACY" => (children' = 0 /\ quote' \in {"LEGACY", "REVIEW", "CANCELLED"})]_vars
NoBlindRetry == [][quote = "UNKNOWN" => quote' # "SCHEDULED"]_vars
RemovalIsFinal == [][quote = "CANCELLED" => quote' = "CANCELLED"]_vars
====
