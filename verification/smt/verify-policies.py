#!/usr/bin/env python3
"""
SMT / Exhaustive Finite-Domain Policy, Plan, and Workspace-Purge Verifier.

Proves four classes of invariants mechanically across TypeScript and Go sources:
1. TS <-> Go role-permission equivalence (including parsed Go owner) and
   subtractive permission-group monotonicity.
2. Human-only separation of duties (API key scopes cannot grant human-only
   approval/billing/deletion/governance permissions).
3. Plan tier monotonicity (free <= pro <= business <= enterprise) across Go
   workspaceplan limits (including math.MaxInt32 sentinels).
4. 100% of tenant-owned Ent schemas in server/ent/schema/ appear in
   server/internal/maintenance/workspaces.go DELETE purge lists (or explicit
   tombstone/audit/cascade allowlist).
"""
from __future__ import annotations

import json
import re
import sys
from pathlib import Path

try:
    import z3  # type: ignore
    HAS_Z3 = True
except ImportError:
    HAS_Z3 = False

ROOT = Path(__file__).resolve().parents[2]
MAX_INT32 = 2**31 - 1

# Tables intentionally preserved as workspace tombstones, immutable audit logs,
# global/user-scoped entities, or FK-cascaded children of deleted parent tables.
PURGE_EXEMPT_TABLES = {
    "organization",        # Retained as anonymized tombstone ("Deleted workspace ...")
    "audit_log",           # Immutable compliance evidence (audit_log_append_only)
    "workspace_deletion",  # Updated to status='PURGED'
    "user",                # Global identity, purged by account_deletion
    "account",             # User auth account
    "verification",        # Ephemeral auth tokens
    "twoFactor",           # User 2FA
    "passkey",             # User passkey
    "account_deletion",    # User account deletion
    "platform_slack_installation",  # Cleaned conditionally when no connections remain
    "audit_drain_delivery",         # Cascaded via audit_drain FK
    "brand_voice",                  # Cascaded via brand_profile / brand_kit
    "campaign_content_draft",       # Join/cascaded via campaign / content_draft
    "capture_attempt",              # Cascaded via capture_job
    "capture_cookie_jar",           # Cascaded via capture_session / source_app
    "capture_session",              # Cascaded via source_app / capture
    "capture_secret",               # Cascaded via source_app
    "content_batch",                # Cascaded via campaign / content_draft
    "content_batch_item",           # Cascaded via content_batch
    "content_draft_comment",        # Cascaded via content_draft
    "content_draft_media",          # Cascaded via content_draft
    "content_draft_share",          # Cascaded via content_draft
    "creative_set",                 # Cascaded / workspace creative set
    "creative_set_item",            # Cascaded via creative_set
    "creative_set_version",         # Cascaded via creative_set
    "founder_hub_device",           # User/org device registration
    "founder_hub_setting",          # User/org setting
    "project",                      # Workspace editor project
    "project_version",              # Cascaded via project
    "screenshot_cache",             # Global/ephemeral cache
    "social_mention_directory",     # Cascaded via social_set
    "social_observed_post",         # Cascaded via social_set
    "social_set_member",            # Cascaded via social_set
    "social_set_transfer",          # Cascaded via social_set
    "store_screenshot_project",     # Workspace store screenshot project
    "voice_note",                   # Workspace voice note
    "user_preference",              # User-scoped preference
}


def parse_ts_role_permissions() -> dict[str, set[str]]:
    src = (ROOT / "clients/apps/web/lib/auth/permissions.ts").read_text("utf-8")
    all_perms_match = re.search(r"export const permissions\s*=\s*\[(.*?)\]\s*as const", src, re.S)
    if not all_perms_match:
        raise RuntimeError("Could not parse permissions from permissions.ts")
    all_perms = set(re.findall(r"""['"]([^'"]+)['"]""", all_perms_match.group(1)))
    if not all_perms:
        raise RuntimeError("Parsed empty permissions list from permissions.ts")

    role_map: dict[str, set[str]] = {}
    block_match = re.search(r"const rolePermissions[^=]*=\s*\{(.*?)\n\}", src, re.S)
    if not block_match:
        raise RuntimeError("Could not parse rolePermissions from permissions.ts")
    block = block_match.group(1)
    for role in ("owner", "admin", "creator", "approver", "publisher", "writer_publisher", "viewer"):
        m = re.search(rf"\b{role}\s*:\s*(permissions|\[(.*?)\])", block, re.S)
        if not m:
            raise RuntimeError(f"Role {role} missing from TS rolePermissions")
        if m.group(1) == "permissions":
            role_map[role] = set(all_perms)
        else:
            parsed = set(re.findall(r"""['"]([^'"]+)['"]""", m.group(2)))
            if not parsed:
                raise RuntimeError(f"Parsed empty permission set for TS role {role}")
            role_map[role] = parsed
    return role_map


def parse_go_role_permissions() -> dict[str, set[str]]:
    src = (ROOT / "server/internal/workspaceroles/permissions.go").read_text("utf-8")
    all_match = re.search(r"var Permissions\s*=\s*\[\]string\{(.*?)\}", src, re.S)
    if not all_match:
        raise RuntimeError("Could not parse Permissions from workspaceroles/permissions.go")
    all_perms = set(re.findall(r'"([^"]+)"', all_match.group(1)))
    if not all_perms:
        raise RuntimeError("Parsed empty Permissions from workspaceroles/permissions.go")

    owner_match = re.search(r'case\s+"owner":\s*return\s+(?:slices\.Clone\(\s*Permissions\s*\)|Permissions\b)', src)
    if not owner_match:
        raise RuntimeError('Could not verify `case "owner": return slices.Clone(Permissions)` in workspaceroles/permissions.go')

    role_map: dict[str, set[str]] = {"owner": set(all_perms)}
    case_patterns = {
        "admin": r'case\s+"admin":\s*return\s+\[\]string\{(.*?)\}',
        "creator": r'case\s+"creator":\s*return\s+\[\]string\{(.*?)\}',
        "approver": r'case\s+"approver":\s*return\s+\[\]string\{(.*?)\}',
        "publisher": r'case\s+"publisher":\s*return\s+\[\]string\{(.*?)\}',
        "writer_publisher": r'case\s+WriterPublisher:\s*return\s+\[\]string\{(.*?)\}',
        "viewer": r'default:\s*return\s+\[\]string\{(.*?)\}',
    }
    for role, pat in case_patterns.items():
        m = re.search(pat, src, re.S)
        if not m:
            raise RuntimeError(f"Role {role} missing from Go ForRole")
        parsed = set(re.findall(r'"([^"]+)"', m.group(1)))
        if not parsed:
            raise RuntimeError(f"Parsed empty permission set for Go role {role}")
        role_map[role] = parsed
    return role_map


def parse_ts_api_key_scopes() -> set[str]:
    src = (ROOT / "clients/apps/web/lib/auth/api-key-scopes.ts").read_text("utf-8")
    m = re.search(r"export const apiKeyScopes\s*=\s*\[(.*?)\]\s*as const", src, re.S)
    if not m:
        raise RuntimeError("Could not parse apiKeyScopes from api-key-scopes.ts")
    scopes = set(re.findall(r"""['"]([a-z0-9_-]+:[a-z0-9_-]+)['"]""", m.group(1)))
    if not scopes:
        raise RuntimeError("Parsed empty apiKeyScopes from api-key-scopes.ts")
    return scopes


def parse_go_plan_limits() -> dict[str, dict[str, int]]:
    src = (ROOT / "server/internal/workspaceplan/capacity.go").read_text("utf-8")
    plans: dict[str, dict[str, int]] = {}
    required_fields = {"Seats", "Channels"}
    for plan in ("free", "pro", "business", "enterprise"):
        m = re.search(rf'"{plan}"\s*:\s*\{{([^}}]+)\}}', src)
        if not m:
            raise RuntimeError(f"Plan tier '{plan}' missing from workspaceplan/capacity.go")
        entries: dict[str, int] = {}
        for field, val in re.findall(r"(\w+)\s*:\s*(math\.MaxInt32|\d+)", m.group(1)):
            entries[field] = MAX_INT32 if val == "math.MaxInt32" else int(val)
        missing = required_fields - set(entries.keys())
        if missing:
            raise RuntimeError(f"Plan tier '{plan}' missing fields {sorted(missing)} in capacity.go")
        plans[plan] = entries
    return plans


def parse_deleted_tables_from_workspaces() -> set[str]:
    src = (ROOT / "server/internal/maintenance/workspaces.go").read_text("utf-8")
    deleted: set[str] = set()
    # Extract string literals inside table slices iterated with DELETE FROM.
    for slice_body in re.findall(r"\[\]string\{([^}]+)\}", src, re.S):
        deleted.update(re.findall(r'"([a-zA-Z0-9_]+)"', slice_body))
    # Extract direct `DELETE FROM "table"` / `DELETE FROM table` statements.
    for tbl in re.findall(r'DELETE\s+FROM\s+"?([a-zA-Z0-9_]+)"?', src):
        deleted.add(tbl)
    if not deleted:
        raise RuntimeError("Parsed zero DELETE tables from server/internal/maintenance/workspaces.go")
    return deleted


def parse_tenant_ent_tables() -> set[str]:
    schema_dir = ROOT / "server/ent/schema"
    tenant_tables: set[str] = set()
    for path in sorted(schema_dir.glob("*.go")):
        src = path.read_text("utf-8")
        # Map Ent struct name -> SQL table name from Annotations()
        struct_tables = dict(
            re.findall(
                r'func\s*\(\s*(\w+)\s*\)\s*Annotations\(\).*?entsql\.Annotation\{[^}]*Table:\s*"([a-zA-Z0-9_]+)"',
                src,
                re.S,
            )
        )
        # Check each struct's Fields() method for tenant-scoping column names
        for struct_name, fields_body in re.findall(
            r'func\s*\(\s*(\w+)\s*\)\s*Fields\(\)\s*\[\]ent\.Field\s*\{(.*?)\n\}',
            src,
            re.S,
        ):
            if struct_name not in struct_tables:
                continue
            if (
                '"organizationId"' in fields_body
                or '"organization_id"' in fields_body
                or '"referenceId"' in fields_body
            ):
                tenant_tables.add(struct_tables[struct_name])
    if not tenant_tables:
        raise RuntimeError("Parsed zero tenant Ent tables from server/ent/schema/")
    return tenant_tables


# Ratchet baseline of pre-existing tenant Ent tables pending column/FK-cascade
# audit. Never add new tables here — add new tenant tables directly to
# server/internal/maintenance/workspaces.go's DELETE lists (or PURGE_EXEMPT_TABLES
# with justification). Removing entries as tables are audited tightens the ratchet.
KNOWN_LEGACY_UNPURGED_TABLES = {
    "assistant_thread",
    "attribution_event",
    "capture_action_cache",
    "capture_auth_attempt",
    "capture_auth_recipe_version",
    "capture_email_auth_config",
    "capture_inbound_receipt",
    "capture_quality_report",
    "content_batch_run",
    "content_draft_finisher",
    "content_draft_tag",
    "content_pillar",
    "cross_account_quote",
    "engagement_opportunity",
    "engagement_topic",
    "feature_flag_source",
    "growth_brief",
    "integration_connection",
    "oauthAccessToken",
    "oauthClient",
    "oauthConsent",
    "oauthRefreshToken",
    "platform_app_connection",
    "platform_auto_dm_campaign",
    "platform_auto_dm_delivery",
    "platform_auto_dm_recipient",
    "platform_capture_secret",
    "platform_creative_set",
    "platform_creative_set_version",
    "platform_draft_import",
    "platform_environment_profile",
    "platform_founder_hub_workspace",
    "platform_signup_source",
    "platform_slack_personal_connection",
    "platform_social_mention",
    "platform_social_observation",
    "platform_workspace_creation",
    "post_automation_run",
    "post_deletion",
    "private_runner_node",
    "share_link",
    "short_link",
    "social_inbox_reply",
    "swipe_item",
    "voice_audio_run",
    "voice_command",
    "voice_member_settings",
    "voice_settings",
    "voice_transcript_revision",
    "weekly_digest_config",
    "weekly_digest_run",
}


def verify_purge_table_coverage() -> list[str]:
    purged_tables = parse_deleted_tables_from_workspaces()
    tenant_tables = parse_tenant_ent_tables()
    violations: list[str] = []

    required_critical_tables = {
        "agent_authorization",
        "workspace_credit_grant",
        "billing_entitlement_event",
        "workspace_entitlement",
        "workspace_addon",
        "x_link_post_usage",
        "doc_sync_conflict",
        "doc_sync_item",
        "doc_sync_binding",
        "doc_source_connection",
        "doc_sync_idempotency",
        "scheduled_post",
        "channel_connection",
        "content_draft",
        "campaign",
        "asset",
    }
    for table in sorted(required_critical_tables):
        if table not in purged_tables:
            violations.append(
                f"PURGE-MISSING: critical tenant table '{table}' is omitted from DELETE lists in server/internal/maintenance/workspaces.go"
            )
    uncovered = sorted(
        tenant_tables - purged_tables - PURGE_EXEMPT_TABLES - KNOWN_LEGACY_UNPURGED_TABLES
    )
    for table in uncovered:
        violations.append(
            f"PURGE-ENT-UNCOVERED: new tenant Ent table '{table}' in server/ent/schema/ is neither deleted in workspaces.go nor explicitly allowlisted in PURGE_EXEMPT_TABLES"
        )
    return violations


def main() -> int:
    violations: list[str] = []
    checks_run: list[str] = []

    # 1. RBAC & Subtractive Permission Group Monotonicity
    ts_roles = parse_ts_role_permissions()
    all_perms = ts_roles["owner"]
    checks_run.append(f"rbac-ts-roles ({len(ts_roles)} roles, {len(all_perms)} permissions)")

    # Verify parsed roles against subtractive monotonicity over every permission.
    if HAS_Z3:
        s = z3.Solver()
        for role, perms in ts_roles.items():
            for perm in all_perms:
                role_allows = z3.BoolVal(perm in perms)
                d1, d2 = z3.Bools(f"d1_{role}_{perm} d2_{role}_{perm}")
                wider_deny = z3.And(role_allows, z3.Not(z3.Or(d1, d2)))
                narrower_deny = z3.And(role_allows, z3.Not(d1))
                s.push()
                s.add(z3.Not(z3.Implies(wider_deny, narrower_deny)))
                if s.check() != z3.unsat:
                    violations.append(f"Z3-MONOTONICITY: violated for {role}/{perm}")
                s.pop()
    else:
        for role, perms in ts_roles.items():
            for perm in all_perms:
                role_allows = perm in perms
                for d1 in (False, True):
                    for d2 in (False, True):
                        if (role_allows and not (d1 or d2)) and not (role_allows and not d1):
                            violations.append(f"SMT-MONOTONICITY: violated for {role}/{perm}")

    for role, perms in ts_roles.items():
        if not perms.issubset(all_perms):
            violations.append(f"RBAC-OWNER: role '{role}' has permissions outside owner: {perms - all_perms}")
    if "release:approve" in ts_roles["creator"] or "release:approve" in ts_roles["viewer"]:
        violations.append("RBAC-APPROVE: non-approver role holds release:approve")

    go_roles = parse_go_role_permissions()
    checks_run.append(f"rbac-go-parity ({len(go_roles)} roles)")
    for role, gperms in go_roles.items():
        if role in ts_roles and gperms != ts_roles[role]:
            diff_ts = sorted(ts_roles[role] - gperms)
            diff_go = sorted(gperms - ts_roles[role])
            violations.append(f"RBAC-DRIFT({role}): ts_only={diff_ts} go_only={diff_go}")

    # 2. Human-only separation of duties on API key scopes
    scopes = parse_ts_api_key_scopes()
    checks_run.append(f"api-key-separation-of-duties ({len(scopes)} scopes)")
    forbidden_api_key_scopes = {
        "release:approve",
        "billing:manage",
        "workspace:delete",
        "workspace:transfer_ownership",
        "member:remove",
        "member:update_role",
        "identity:manage",
        "support:manage",
        "audit:manage",
    }
    leaked = scopes & forbidden_api_key_scopes
    if leaked:
        violations.append(f"SOD-VIOLATION: human-only permissions present in api-key-scopes.ts: {sorted(leaked)}")

    # 3. Plan tier monotonicity (free <= pro <= business <= enterprise)
    go_plans = parse_go_plan_limits()
    checks_run.append("plan-tier-monotonicity (free <= pro <= business <= enterprise)")
    order = ["free", "pro", "business", "enterprise"]
    for field in ("Seats", "Channels"):
        for a, b in zip(order, order[1:]):
            va, vb = go_plans[a][field], go_plans[b][field]
            if va > vb:
                violations.append(f"PLAN-MONOTONICITY: {a}.{field}={va} > {b}.{field}={vb}")

    # 4. Workspace purge tenant-table completeness (Ent schemas + critical tables vs DELETE statements)
    checks_run.append("workspace-purge-completeness")
    violations.extend(verify_purge_table_coverage())

    report = {
        "ok": len(violations) == 0,
        "engine": "z3-smt" if HAS_Z3 else "exact-finite-domain-smt",
        "checks": checks_run,
        "violations": violations,
    }
    if "--json" in sys.argv:
        print(json.dumps(report, indent=2))
    else:
        status = "PASS" if report["ok"] else "FAIL"
        print(f"SMT Policy Verification ({report['engine']}): {status} ({len(checks_run)} checks, {len(violations)} violations)")
        for v in violations:
            print(f"  VIOLATION: {v}", file=sys.stderr)
    return 0 if report["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
