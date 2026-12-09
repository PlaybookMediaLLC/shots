/-
  Lean 4 formal proof of core algebraic laws for single-line 3-way merge
  (the per-line decision kernel underlying server/internal/docsync/diff3.go).

  Proves:
  1. `mergeLine_identity_left`: merging unchanged local (`local = base`) yields `remote`.
  2. `mergeLine_identity_right`: merging unchanged remote (`remote = base`) yields `local`.
  3. `mergeLine_agreement`: when `local = remote`, merge is clean with zero conflict.
  4. `mergeLine_clean_commutative`: clean merges are symmetric in `(local, remote)`.
-/

inductive MergeResult (α : Type) where
  | clean (val : α)
  | conflict (left right : α)
  deriving Repr, DecidableEq

def mergeLine [DecidableEq α] (base localVal remoteVal : α) : MergeResult α :=
  if localVal = remoteVal then
    MergeResult.clean localVal
  else if localVal = base then
    MergeResult.clean remoteVal
  else if remoteVal = base then
    MergeResult.clean localVal
  else
    MergeResult.conflict localVal remoteVal

theorem mergeLine_identity_left [DecidableEq α] (b r : α) :
    mergeLine b b r = MergeResult.clean r := by
  unfold mergeLine
  by_cases h : b = r <;> simp [h]

theorem mergeLine_identity_right [DecidableEq α] (b l : α) :
    mergeLine b l b = MergeResult.clean l := by
  unfold mergeLine
  by_cases h : l = b <;> simp [h]

theorem mergeLine_agreement [DecidableEq α] (b x : α) :
    mergeLine b x x = MergeResult.clean x := by
  unfold mergeLine
  simp

theorem mergeLine_clean_commutative [DecidableEq α] (b l r v : α) :
    mergeLine b l r = MergeResult.clean v → mergeLine b r l = MergeResult.clean v := by
  unfold mergeLine
  by_cases hlr : l = r
  · subst hlr; simp
  · by_cases hlb : l = b
    · subst hlb
      have hrl : r ≠ l := Ne.symm hlr
      simp [hlr, hrl]
    · by_cases hrb : r = b
      · subst hrb
        have hrl : r ≠ l := Ne.symm hlr
        simp [hlr, hrl, hlb]
      · simp [hlr, hlb, hrb]
