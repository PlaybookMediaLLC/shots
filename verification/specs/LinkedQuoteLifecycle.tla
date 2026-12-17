---- MODULE LinkedQuoteLifecycle ----
EXTENDS Naturals

\* One immutable confirmation on one source account. Times use abstract slots.
VARIABLES root, quote, delay, published, due, children
vars == <<root, quote, delay, published, due, children>>

Init == /\ root = "DRAFT" /\ quote = "NEW" /\ delay = 0
        /\ published = 0 /\ due = 0 /\ children = 0

Confirm == /\ quote = "NEW" /\ quote' = "PENDING" /\ delay' \in 1..2
           /\ UNCHANGED <<root, published, due, children>>

Plan == /\ root \in {"DRAFT", "SCHEDULED"} /\ quote = "PENDING"
        /\ root' \in {"DRAFT", "SCHEDULED"}
        /\ UNCHANGED <<quote, delay, published, due, children>>

Ambiguous == /\ root = "SCHEDULED" /\ quote = "PENDING"
             /\ root' = "UNKNOWN"
             /\ UNCHANGED <<quote, delay, published, due, children>>

\* A provider receipt can release a confirmed child in the same transaction.
\* A human recovery records the source but holds the child for separate review.
Receipt == /\ root \in {"SCHEDULED", "UNKNOWN"}
           /\ quote \in {"PENDING", "CANCELLED"}
           /\ published' \in 1..3 /\ root' = "PUBLISHED"
           /\ quote' \in (IF quote = "CANCELLED" THEN {"CANCELLED"}
                          ELSE IF root = "UNKNOWN" THEN {"REVIEW"}
                          ELSE {"SCHEDULED", "FAILED", "REVIEW"})
           /\ IF quote' = "SCHEDULED"
                 THEN /\ due' = published' + delay /\ children' = children + 1
                 ELSE UNCHANGED <<due, children>>
           /\ UNCHANGED delay

\* Only an authorized publisher reviewing the exact receipt can release
\* a recovered link or a legacy link without an identified author.
Reconfirm == /\ root = "PUBLISHED" /\ quote = "REVIEW"
             /\ quote' = "SCHEDULED" /\ children' = children + 1
             /\ due' = published + delay
             /\ UNCHANGED <<root, delay, published>>

Remove == /\ quote \in {"PENDING", "SCHEDULED", "REVIEW"}
          /\ quote' = "CANCELLED"
          /\ UNCHANGED <<root, delay, published, due, children>>

Detach == /\ root = "DRAFT" /\ quote = "PENDING"
          /\ root' = "DELETED" /\ quote' = "DETACHED"
          /\ UNCHANGED <<delay, published, due, children>>

Claim == /\ quote = "SCHEDULED" /\ quote' = "PROCESSING"
         /\ UNCHANGED <<root, delay, published, due, children>>

Finish == /\ quote = "PROCESSING" /\ quote' \in {"PUBLISHED", "FAILED", "UNKNOWN"}
          /\ UNCHANGED <<root, delay, published, due, children>>

CheckChild == /\ quote = "UNKNOWN" /\ quote' \in {"PUBLISHED", "FAILED"}
              /\ UNCHANGED <<root, delay, published, due, children>>

\* An explicit retry replaces a known failed attempt of this logical child.
RetryChild == /\ children = 1 /\ quote = "FAILED" /\ quote' = "SCHEDULED"
              /\ UNCHANGED <<root, delay, published, due, children>>

Next == Confirm \/ Plan \/ Ambiguous \/ Receipt \/ Reconfirm \/ Remove \/ Detach
        \/ Claim \/ Finish \/ CheckChild \/ RetryChild
Spec == Init /\ [][Next]_vars
ReceiptBeforeChild == children = 0 \/ (root = "PUBLISHED" /\ published > 0 /\ due = published + delay)
AtMostOneChild == children <= 1
NoDetachedSend == root # "DELETED" \/ (quote = "DETACHED" /\ children = 0)
RecoveryNeedsReview == [][(root = "UNKNOWN" /\ root' = "PUBLISHED") => children' = children]_vars
NoBlindRetry == [][quote = "UNKNOWN" => quote' # "SCHEDULED"]_vars
RemovalIsFinal == [][quote = "CANCELLED" => quote' = "CANCELLED"]_vars
====
