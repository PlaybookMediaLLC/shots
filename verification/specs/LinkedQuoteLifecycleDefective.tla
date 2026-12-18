---- MODULE LinkedQuoteLifecycleDefective ----
EXTENDS LinkedQuoteLifecycle

\* Negative control: a timeout is mistaken for a publication receipt.
AssumeLive == /\ root = "UNKNOWN" /\ quote = "PENDING"
              /\ quote' = "SCHEDULED" /\ due' = 2 /\ children' = children + 1
              /\ UNCHANGED <<root, delay, published, reviewed, removed>>
DefectiveNext == Next \/ AssumeLive
====
