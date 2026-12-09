-- Shots Founder Hub authority change feed (Separate-DB Phase 3) and
-- Shots-owned referral tables (Separate-DB Phase 4), eliminating Shots Go
-- direct SQL access into founder_hub.* schemas.

CREATE TABLE IF NOT EXISTS public.platform_founder_hub_change (
  seq bigserial PRIMARY KEY,
  kind text NOT NULL CHECK (kind IN ('account', 'workspace')),
  entity_id uuid NOT NULL,
  at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS platform_founder_hub_change_at_idx
  ON public.platform_founder_hub_change (at);

CREATE OR REPLACE FUNCTION public.record_founder_hub_account_change()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
  v_user_id text;
  v_account_id uuid;
BEGIN
  IF TG_TABLE_NAME = 'user' THEN
    v_user_id := COALESCE(NEW.id, OLD.id);
  ELSE
    v_user_id := COALESCE(NEW."userId", OLD."userId");
  END IF;
  IF v_user_id IS NULL THEN
    RETURN COALESCE(NEW, OLD);
  END IF;
  SELECT "accountUserId" INTO v_account_id
  FROM public.platform_founder_hub_user
  WHERE "userId" = v_user_id;
  IF v_account_id IS NOT NULL THEN
    INSERT INTO public.platform_founder_hub_change (kind, entity_id)
    VALUES ('account', v_account_id);
  END IF;
  RETURN COALESCE(NEW, OLD);
END;
$$;

CREATE OR REPLACE FUNCTION public.record_founder_hub_workspace_change()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
  v_org_id text;
  v_workspace_id uuid;
BEGIN
  IF TG_TABLE_NAME = 'organization' THEN
    v_org_id := COALESCE(NEW.id, OLD.id);
  ELSE
    v_org_id := COALESCE(NEW."organizationId", OLD."organizationId");
  END IF;
  IF v_org_id IS NULL THEN
    RETURN COALESCE(NEW, OLD);
  END IF;
  SELECT "workspaceId" INTO v_workspace_id
  FROM public.platform_founder_hub_workspace
  WHERE "organizationId" = v_org_id;
  IF v_workspace_id IS NOT NULL THEN
    INSERT INTO public.platform_founder_hub_change (kind, entity_id)
    VALUES ('workspace', v_workspace_id);
  END IF;
  RETURN COALESCE(NEW, OLD);
END;
$$;

DROP TRIGGER IF EXISTS platform_fh_change_user ON public."user";
CREATE TRIGGER platform_fh_change_user
  AFTER INSERT OR UPDATE OR DELETE ON public."user"
  FOR EACH ROW EXECUTE FUNCTION public.record_founder_hub_account_change();

DROP TRIGGER IF EXISTS platform_fh_change_account_deletion ON public.account_deletion_request;
CREATE TRIGGER platform_fh_change_account_deletion
  AFTER INSERT OR UPDATE OR DELETE ON public.account_deletion_request
  FOR EACH ROW EXECUTE FUNCTION public.record_founder_hub_account_change();

DROP TRIGGER IF EXISTS platform_fh_change_org ON public.organization;
CREATE TRIGGER platform_fh_change_org
  AFTER INSERT OR UPDATE OR DELETE ON public.organization
  FOR EACH ROW EXECUTE FUNCTION public.record_founder_hub_workspace_change();

DROP TRIGGER IF EXISTS platform_fh_change_member ON public.member;
CREATE TRIGGER platform_fh_change_member
  AFTER INSERT OR UPDATE OR DELETE ON public.member
  FOR EACH ROW EXECUTE FUNCTION public.record_founder_hub_workspace_change();

DROP TRIGGER IF EXISTS platform_fh_change_entitlement ON public.workspace_entitlement;
CREATE TRIGGER platform_fh_change_entitlement
  AFTER INSERT OR UPDATE OR DELETE ON public.workspace_entitlement
  FOR EACH ROW EXECUTE FUNCTION public.record_founder_hub_workspace_change();

DROP TRIGGER IF EXISTS platform_fh_change_ws_deletion ON public.workspace_deletion;
CREATE TRIGGER platform_fh_change_ws_deletion
  AFTER INSERT OR UPDATE OR DELETE ON public.workspace_deletion
  FOR EACH ROW EXECUTE FUNCTION public.record_founder_hub_workspace_change();

-- Shots-owned referral links & claims (replacing founder_hub.referral_* SQL RPCs).
CREATE TABLE IF NOT EXISTS public.platform_referral_link (
  user_id text PRIMARY KEY REFERENCES public."user"(id) ON DELETE CASCADE,
  code text NOT NULL UNIQUE,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS public.platform_referral_claim (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  referrer_user_id text NOT NULL REFERENCES public."user"(id) ON DELETE CASCADE,
  referred_user_id text NOT NULL UNIQUE REFERENCES public."user"(id) ON DELETE CASCADE,
  code text NOT NULL,
  status text NOT NULL DEFAULT 'claimed' CHECK (status IN ('claimed', 'rewarded')),
  reward_months integer NOT NULL DEFAULT 1 CHECK (reward_months >= 0),
  created_at timestamptz NOT NULL DEFAULT now(),
  rewarded_at timestamptz NULL,
  CHECK (referrer_user_id <> referred_user_id)
);

CREATE INDEX IF NOT EXISTS platform_referral_claim_referrer_idx
  ON public.platform_referral_claim (referrer_user_id, created_at DESC);
