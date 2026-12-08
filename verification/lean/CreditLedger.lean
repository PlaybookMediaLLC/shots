/-
  Lean 4 formal proof of Shots' atomic multi-pack credit draw invariant
  (server/internal/product/credits.go: drawCredits).

  Proves:
  1. `drawStep_conserves`: `drawn + totalRemaining after = totalRemaining before`
     for all grant lists and draw amounts.
  2. `drawStep_sufficient`: when `amount ≤ totalRemaining grants`, `drawStep` draws
     the exact requested `amount`.
  3. `atomicDraw_all_or_nothing`: either the full requested `amount` is drawn
     (when `amount ≤ totalRemaining grants`) or `0` is drawn and grants are unchanged
     (when `amount > totalRemaining grants`).
-/

structure CreditGrant where
  remaining : Nat
  deriving Repr, DecidableEq

def totalRemaining : List CreditGrant → Nat
  | [] => 0
  | g :: gs => g.remaining + totalRemaining gs

def drawStep : Nat → List CreditGrant → Nat × List CreditGrant
  | 0, gs => (0, gs)
  | _, [] => (0, [])
  | amount, g :: gs =>
    let take := Nat.min amount g.remaining
    let g' : CreditGrant := { remaining := g.remaining - take }
    let rest := drawStep (amount - take) gs
    (take + rest.1, g' :: rest.2)

def atomicDraw (amount : Nat) (grants : List CreditGrant) : Nat × List CreditGrant :=
  if amount ≤ totalRemaining grants then
    drawStep amount grants
  else
    (0, grants)

theorem drawStep_conserves :
    ∀ (amount : Nat) (grants : List CreditGrant),
      (drawStep amount grants).1 + totalRemaining (drawStep amount grants).2 =
        totalRemaining grants
  | 0, gs => by simp [drawStep]
  | _ + 1, [] => by simp [drawStep, totalRemaining]
  | n + 1, g :: gs => by
    have ih := drawStep_conserves (n + 1 - Nat.min (n + 1) g.remaining) gs
    have hle : Nat.min (n + 1) g.remaining ≤ g.remaining := Nat.min_le_right _ _
    simp only [drawStep, totalRemaining]
    omega

theorem drawStep_sufficient :
    ∀ (amount : Nat) (grants : List CreditGrant),
      amount ≤ totalRemaining grants →
        (drawStep amount grants).1 = amount
  | 0, _, _ => by simp [drawStep]
  | n + 1, [], h => by simp [totalRemaining] at h
  | n + 1, g :: gs, h => by
    have hleL : Nat.min (n + 1) g.remaining ≤ n + 1 := Nat.min_le_left _ _
    have hleR : Nat.min (n + 1) g.remaining ≤ g.remaining := Nat.min_le_right _ _
    simp only [totalRemaining] at h
    have hrest : n + 1 - Nat.min (n + 1) g.remaining ≤ totalRemaining gs := by omega
    have ih := drawStep_sufficient (n + 1 - Nat.min (n + 1) g.remaining) gs hrest
    simp only [drawStep]
    omega

theorem atomicDraw_conserves (amount : Nat) (grants : List CreditGrant) :
    (atomicDraw amount grants).1 + totalRemaining (atomicDraw amount grants).2 =
      totalRemaining grants := by
  unfold atomicDraw
  split
  · exact drawStep_conserves amount grants
  · simp

theorem atomicDraw_all_or_nothing (amount : Nat) (grants : List CreditGrant) :
    (amount ≤ totalRemaining grants ∧ (atomicDraw amount grants).1 = amount) ∨
      (amount > totalRemaining grants ∧ atomicDraw amount grants = (0, grants)) := by
  unfold atomicDraw
  by_cases h : amount ≤ totalRemaining grants
  · left
    refine ⟨h, ?_⟩
    simp only [h, ↓reduceIte]
    exact drawStep_sufficient amount grants h
  · right
    refine ⟨Nat.lt_of_not_le h, ?_⟩
    simp [h]
