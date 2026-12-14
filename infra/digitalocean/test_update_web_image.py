import copy
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location("update_web_image", Path(__file__).with_name("update-web-image.py"))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class UpdateWebImageTest(unittest.TestCase):
    def setUp(self):
        image = dict(module.IMAGE, digest="sha256:" + "a" * 64)
        self.base = {"spec": {
            "services": [
                {"name": "web", "image": image, "envs": [{"key": "REDIS_URL", "value": "old", "type": "SECRET"},
                                                         {"key": "DATABASE_URL", "value": "old", "type": "SECRET"},
                                                         {"key": "R2_SECRET_ACCESS_KEY", "value": "old", "type": "SECRET"},
                                                         {"key": "R2_ENDPOINT", "value": "old", "type": "GENERAL"},
                                                         {"key": "PLATFORM_RENDER_SERVICE_URL", "value": "http://design-renderer:8080", "type": "GENERAL"}]},
                {"name": "storage"}, {"name": "design-renderer"},
                {"name": "screenshot-studio-backend"},
            ],
            "jobs": [
                {"name": "platform-migrate", "image": {"tag": "social-backend-sha"}},
                {"name": "social-migrate"},
            ],
            "domains": [{"domain": "shots.oppulence.io"}],
        }}

    def test_updates_only_web_image_and_refreshes_scoped_credentials(self):
        tag = "web-" + "b" * 40
        cdp = {"PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools", "PLATFORM_RENDER_CDP_TOKEN": "cdp-token"}
        result = module.update_web_image(self.base, tag, {"REDIS_URL": "runtime-redis", **cdp})
        self.assertEqual(result["services"][0]["image"], dict(module.IMAGE, tag=tag))
        self.assertEqual(result["jobs"], self.base["spec"]["jobs"])
        self.assertEqual(result["services"][0]["envs"][0]["value"], "runtime-redis")
        web_keys = {item["key"] for item in result["services"][0]["envs"]}
        self.assertFalse(web_keys & {"DATABASE_URL", "R2_SECRET_ACCESS_KEY", "R2_ENDPOINT", "PLATFORM_RENDER_SERVICE_URL"})
        web_envs = {item["key"]: item for item in result["services"][0]["envs"]}
        self.assertEqual(web_envs["PLATFORM_RENDER_CDP_URL"]["value"], "wss://render.example/devtools")
        self.assertEqual(web_envs["PLATFORM_RENDER_CDP_TOKEN"]["value"], "cdp-token")
        self.assertNotIn("design-renderer", {item["name"] for item in result["services"]})
        # The renderer is already gone on later deploys; the token is required.
        again = module.update_web_image(result, tag, {"REDIS_URL": "runtime-redis", **cdp})
        self.assertEqual(len(again["services"][0]["envs"]), len({item["key"] for item in again["services"][0]["envs"]}))
        with self.assertRaisesRegex(ValueError, "PLATFORM_RENDER_CDP_TOKEN"):
            module.update_web_image(result, tag, {"REDIS_URL": "runtime-redis",
                                                  "PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools"})
        self.assertIn({"key": "CLIENT_IP_SOURCE", "value": "digitalocean",
                       "type": "GENERAL", "scope": "RUN_TIME"}, result["services"][0]["envs"])
        self.assertEqual(result["domains"], self.base["spec"]["domains"])
        self.assertEqual(self.base["spec"]["services"][0]["image"]["digest"], "sha256:" + "a" * 64)

    def test_web_deploy_preserves_the_backend_managed_workflow_key(self):
        key = "PLATFORM_WORKFLOW_RENDER_KEY"
        live = {"key": key, "value": "EV[shared]", "type": "SECRET", "scope": "RUN_TIME"}
        secrets = {"REDIS_URL": "runtime-redis", "PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools",
                   "PLATFORM_RENDER_CDP_TOKEN": "cdp-token"}
        supplied = {**secrets, "PLATFORM_WORKFLOW_RENDER_URL": "http://web", key: "b" * 64}
        first = module.update_web_image(self.base, "web-" + "a" * 40, supplied)
        self.assertFalse(any("WORKFLOW_RENDER" in e["key"] for e in first["services"][0]["envs"]))

        self.base["spec"]["services"][0]["envs"].append(live)
        for settings in (secrets, supplied):
            spec = module.update_web_image(self.base, "web-" + "b" * 40, settings)
            self.assertEqual([e for e in spec["services"][0]["envs"] if "WORKFLOW_RENDER" in e["key"]], [live])

    def test_removes_backend_slack_credentials_from_web(self):
        keys = {"SLACK_CLIENT_ID", "SLACK_CLIENT_SECRET", "PLATFORM_SLACK_CALLBACK_URL",
                "PLATFORM_NOTIFICATION_ENCRYPTION_KEY"}
        web = self.base["spec"]["services"][0]
        web["envs"] += [{"key": key, "value": "old", "type": "SECRET"} for key in keys]
        web["envs"].append({"key": "INTEGRATION_ENCRYPTION_KEY", "value": "legacy", "type": "SECRET"})
        result = module.update_web_image(self.base, "web-" + "b" * 40)
        remaining = {item["key"] for item in result["services"][0]["envs"]}
        self.assertFalse(remaining & keys)
        self.assertIn("INTEGRATION_ENCRYPTION_KEY", remaining)

    def test_adds_stripe_billing_once_infisical_has_it(self):
        tag = "web-" + "b" * 40
        base = {"REDIS_URL": "runtime-redis", "PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools",
                "PLATFORM_RENDER_CDP_TOKEN": "cdp-token"}
        without = module.update_web_image(self.base, tag, base)
        self.assertFalse({item["key"] for item in without["services"][0]["envs"]} & set(module.STRIPE_PRICE_KEYS))
        stripe = {"STRIPE_SECRET_KEY": "sk", "STRIPE_WEBHOOK_SECRET": "whsec",
                  "STRIPE_PRICE_FOUNDER_HUB_MONTHLY": "price_fh", "STRIPE_PRICE_FOUNDER_HUB_ANNUAL": "price_fh_yr",
                  "STRIPE_PRICE_PRO_MONTHLY": "price_pro"}
        result = module.update_web_image(self.base, tag, {**base, **stripe})
        envs = {item["key"]: item for item in result["services"][0]["envs"]}
        self.assertEqual((envs["STRIPE_SECRET_KEY"]["type"], envs["STRIPE_SECRET_KEY"]["value"]), ("SECRET", "sk"))
        self.assertEqual((envs["STRIPE_WEBHOOK_SECRET"]["type"], envs["STRIPE_WEBHOOK_SECRET"]["value"]), ("SECRET", "whsec"))
        self.assertEqual((envs["STRIPE_PRICE_FOUNDER_HUB_MONTHLY"]["type"], envs["STRIPE_PRICE_FOUNDER_HUB_MONTHLY"]["value"]),
                         ("GENERAL", "price_fh"))
        self.assertEqual((envs["STRIPE_PRICE_FOUNDER_HUB_ANNUAL"]["type"], envs["STRIPE_PRICE_FOUNDER_HUB_ANNUAL"]["value"]),
                         ("GENERAL", "price_fh_yr"))
        self.assertEqual((envs["STRIPE_PRICE_PRO_MONTHLY"]["type"], envs["STRIPE_PRICE_PRO_MONTHLY"]["value"]),
                         ("GENERAL", "price_pro"))
        again = module.update_web_image(result, tag, {**base, **stripe})
        self.assertEqual(len(again["services"][0]["envs"]), len({item["key"] for item in again["services"][0]["envs"]}))

    def test_google_drive_import_follows_infisical(self):
        tag = "web-" + "b" * 40
        base = {"REDIS_URL": "runtime-redis", "PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools",
                "PLATFORM_RENDER_CDP_TOKEN": "cdp-token"}
        picker = {"GOOGLE_PICKER_API_KEY": "AIza-key", "GOOGLE_PICKER_APP_ID": "123456789012",
                  "GOOGLE_PICKER_CLIENT_ID": "client.apps.googleusercontent.com"}
        result = module.update_web_image(self.base, tag, {**base, **picker})
        envs = {item["key"]: item for item in result["services"][0]["envs"]}
        for key, value in picker.items():
            self.assertEqual((envs[key]["type"], envs[key]["value"]), ("GENERAL", value))
        again = module.update_web_image(result, tag, {**base, **picker})
        self.assertEqual(len(again["services"][0]["envs"]), len({item["key"] for item in again["services"][0]["envs"]}))
        # Removing the keys from Infisical turns the import off.
        removed = module.update_web_image(result, tag, base)
        self.assertFalse({item["key"] for item in removed["services"][0]["envs"]} & set(module.GOOGLE_PICKER_KEYS))

    def test_adds_founder_hub_auth_secret_and_mcp_url_from_infisical(self):
        tag = "web-" + "b" * 40
        base = {"REDIS_URL": "runtime-redis", "PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools",
                "PLATFORM_RENDER_CDP_TOKEN": "cdp-token"}
        without = module.update_web_image(self.base, tag, base)
        self.assertFalse({item["key"] for item in without["services"][0]["envs"]}
                         & set(module.FOUNDER_HUB_SECRET_KEYS + module.FOUNDER_HUB_GENERAL_KEYS))
        token_v1 = "fh-secret-token-" + "1" * 24
        token_v2 = "fh-rotated-token-" + "2" * 24
        founder_hub = {"SHOTS_AUTH_SERVICE_TOKEN": token_v1,
                       "FOUNDER_HUB_MCP_URL": "https://hub.example/mcp",
                       "FOUNDER_HUB_WEB_ORIGIN": "https://hub.example"}
        result = module.update_web_image(self.base, tag, {**base, **founder_hub})
        envs = {item["key"]: item for item in result["services"][0]["envs"]}
        self.assertEqual((envs["SHOTS_AUTH_SERVICE_TOKEN"]["type"], envs["SHOTS_AUTH_SERVICE_TOKEN"]["scope"],
                          envs["SHOTS_AUTH_SERVICE_TOKEN"]["value"]),
                         ("SECRET", "RUN_TIME", token_v1))
        self.assertEqual((envs["FOUNDER_HUB_MCP_URL"]["type"], envs["FOUNDER_HUB_MCP_URL"]["scope"],
                          envs["FOUNDER_HUB_MCP_URL"]["value"]),
                         ("GENERAL", "RUN_TIME", "https://hub.example/mcp"))
        self.assertEqual((envs["FOUNDER_HUB_WEB_ORIGIN"]["type"], envs["FOUNDER_HUB_WEB_ORIGIN"]["scope"],
                          envs["FOUNDER_HUB_WEB_ORIGIN"]["value"]),
                         ("GENERAL", "RUN_TIME", "https://hub.example"))
        # Re-deploys update both values in place without duplicating keys.
        updated = module.update_web_image(
            result, tag, {**base, "SHOTS_AUTH_SERVICE_TOKEN": token_v2,
                          "FOUNDER_HUB_MCP_URL": "https://hub-v2.example/mcp"})
        updated_envs = {item["key"]: item for item in updated["services"][0]["envs"]}
        self.assertEqual(len(updated["services"][0]["envs"]), len(updated_envs))
        self.assertEqual(updated_envs["SHOTS_AUTH_SERVICE_TOKEN"]["value"], token_v2)
        self.assertEqual(updated_envs["FOUNDER_HUB_MCP_URL"]["value"], "https://hub-v2.example/mcp")
        # Removing FOUNDER_HUB_MCP_URL drops it while secrets=None preserves existing envs.
        removed_mcp = module.update_web_image(updated, tag, {**base, "SHOTS_AUTH_SERVICE_TOKEN": token_v2})
        self.assertNotIn("FOUNDER_HUB_MCP_URL", {item["key"] for item in removed_mcp["services"][0]["envs"]})
        preserved = module.update_web_image(updated, tag)
        self.assertIn("SHOTS_AUTH_SERVICE_TOKEN", {item["key"] for item in preserved["services"][0]["envs"]})
        # Once wired on the live spec, dropping the secret from Infisical fails closed.
        with self.assertRaisesRegex(ValueError, "Missing Infisical secret: SHOTS_AUTH_SERVICE_TOKEN"):
            module.update_web_image(removed_mcp, tag, base)

    def test_rejects_invalid_founder_hub_secret_and_mcp_url(self):
        tag = "web-" + "b" * 40
        base = {"REDIS_URL": "runtime-redis", "PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools",
                "PLATFORM_RENDER_CDP_TOKEN": "cdp-token"}
        for bad_token in ("   ", "too-short-token", " " + "x" * 32, "x" * 32 + "\n"):
            with self.subTest(bad_token=repr(bad_token)):
                with self.assertRaisesRegex(ValueError, "Invalid Infisical secret: SHOTS_AUTH_SERVICE_TOKEN"):
                    module.update_web_image(self.base, tag, {**base, "SHOTS_AUTH_SERVICE_TOKEN": bad_token})
        for bad_url in (
            "   ",
            "http://hub.example/mcp",
            "https://hub.example",
            "https://hub.example/mcp/",
            " https://hub.example/mcp ",
            "https://user:pass@hub.example/mcp",
            "https://hub.example/mcp?foo=bar",
            "https://hub.example/mcp#frag",
        ):
            with self.subTest(bad_url=repr(bad_url)):
                with self.assertRaisesRegex(ValueError, "Invalid Infisical setting: FOUNDER_HUB_MCP_URL"):
                    module.update_web_image(self.base, tag, {**base, "FOUNDER_HUB_MCP_URL": bad_url})

    def test_content_drafts_and_collab_follow_infisical(self):
        tag = "web-" + "b" * 40
        base = {"REDIS_URL": "runtime-redis", "PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools",
                "PLATFORM_RENDER_CDP_TOKEN": "cdp-token", "BETTER_AUTH_URL": "https://shots.example.com"}
        off = {item["key"] for item in module.update_web_image(self.base, tag, base)["services"][0]["envs"]}
        self.assertFalse(off & {"PLATFORM_CONTENT_DRAFTS", "PLATFORM_COLLAB_URL"})
        with_collab = dict(self.base["spec"], services=self.base["spec"]["services"] + [{"name": "collab"}])
        result = module.update_web_image(with_collab, tag, {**base, "PLATFORM_CONTENT_DRAFTS": "enabled"})
        envs = {item["key"]: item["value"] for item in result["services"][0]["envs"]}
        self.assertEqual(envs["PLATFORM_CONTENT_DRAFTS"], "enabled")
        self.assertEqual(envs["PLATFORM_COLLAB_URL"], "wss://shots.example.com/collab")
        self.assertIn("collab", {item["name"] for item in result["services"]})
        again = module.update_web_image(result, tag, {**base, "PLATFORM_CONTENT_DRAFTS": "enabled"})
        self.assertEqual(len(again["services"][0]["envs"]), len({item["key"] for item in again["services"][0]["envs"]}))

    def test_password_sign_in_follows_infisical_and_unset_keeps_the_live_value(self):
        tag = "web-" + "b" * 40
        base = {"REDIS_URL": "runtime-redis", "PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools",
                "PLATFORM_RENDER_CDP_TOKEN": "cdp-token", "BETTER_AUTH_URL": "https://shots.example.com"}
        live = copy.deepcopy(self.base)
        live["spec"]["services"][0]["envs"].append({"key": "AUTH_ENABLE_PASSWORD", "value": "false", "type": "GENERAL", "scope": "RUN_TIME"})
        def values(result):
            return [item["value"] for item in result["services"][0]["envs"] if item["key"] == "AUTH_ENABLE_PASSWORD"]
        self.assertEqual(values(module.update_web_image(copy.deepcopy(live), tag, base)), ["false"])
        self.assertEqual(values(module.update_web_image(copy.deepcopy(live), tag, {**base, "AUTH_ENABLE_PASSWORD": "true"})), ["true"])

    def test_every_web_secret_comes_from_infisical(self):
        tag = "web-" + "b" * 40
        cdp = {"PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools", "PLATFORM_RENDER_CDP_TOKEN": "cdp-token"}
        self.base["spec"]["services"][0]["envs"].append(
            {"key": "GITHUB_APP_WEBHOOK_SECRET", "value": "EV[live]", "type": "SECRET"})
        with self.assertRaisesRegex(ValueError, "Missing Infisical secret: GITHUB_APP_WEBHOOK_SECRET"):
            module.update_web_image(self.base, tag, {"REDIS_URL": "runtime-redis", **cdp})
        result = module.update_web_image(self.base, tag, {"REDIS_URL": "runtime-redis",
                                                          "GITHUB_APP_WEBHOOK_SECRET": "fresh", **cdp})
        envs = {item["key"]: item["value"] for item in result["services"][0]["envs"]}
        self.assertEqual(envs["GITHUB_APP_WEBHOOK_SECRET"], "fresh")

    def test_telemetry_settings_removed_from_infisical_leave_the_web(self):
        envs = self.base["spec"]["services"][0]["envs"]
        envs += [{"key": "OTEL_ENABLED", "value": "true", "type": "SECRET"},
                 {"key": "OTEL_EXPORTER_OTLP_TRACES_HEADERS", "value": "authorization=Bearer old", "type": "SECRET"}]
        secrets = {"REDIS_URL": "redis", "PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools",
                   "PLATFORM_RENDER_CDP_TOKEN": "cdp-token", "OTEL_ENABLED": "true"}
        result = module.update_web_image(self.base, "web-" + "b" * 40, secrets)
        web_envs = {item["key"]: item["value"] for item in result["services"][0]["envs"]}
        self.assertEqual(web_envs["OTEL_ENABLED"], "true")
        self.assertNotIn("OTEL_EXPORTER_OTLP_TRACES_HEADERS", web_envs)

    def test_rejects_unexpected_topology_and_missing_secret(self):
        tag = "web-" + "b" * 40
        with self.assertRaisesRegex(ValueError, "Missing Infisical"):
            module.update_web_image(self.base, tag, {})
        bad = {"spec": {**self.base["spec"], "services": self.base["spec"]["services"][:-1]}}
        with self.assertRaisesRegex(ValueError, "topology changed"):
            module.update_web_image(bad, tag)
        with self.assertRaisesRegex(ValueError, "commit SHA"):
            module.update_web_image(self.base, "latest")
        legacy = {"spec": {**self.base["spec"], "jobs": [{"name": "web-migrate"}, {"name": "social-migrate"}]}}
        with self.assertRaisesRegex(ValueError, "Deploy the backend first"):
            module.update_web_image(legacy, tag)

    def test_supports_retired_storage_and_single_migration_job(self):
        cleaned = {"spec": {**self.base["spec"],
            "services": [item for item in self.base["spec"]["services"] if item["name"] != "storage"],
            "jobs": [self.base["spec"]["jobs"][0]],
        }}
        result = module.update_web_image(cleaned, "web-" + "b" * 40)
        self.assertEqual({item["name"] for item in result["services"]}, {"web", "screenshot-studio-backend"})
        self.assertEqual(result["jobs"], cleaned["spec"]["jobs"])

    def test_provisions_and_withdraws_optional_web_ai_settings_from_infisical(self):
        tag = "web-" + "b" * 40
        base = {"REDIS_URL": "runtime-redis", "PLATFORM_RENDER_CDP_URL": "wss://render.example/devtools",
                "PLATFORM_RENDER_CDP_TOKEN": "cdp-token"}
        ai_secrets = {
            "OPENROUTER_API_KEY": "or-live-key",
            "OPENUI_GATEWAY_API_KEY": "openui-key",
            "THESYS_API_KEY": "thesys-key",
        }
        ai_general = {
            "PLATFORM_AI_MODEL_FAST": "anthropic/claude-haiku-5.5",
            "PLATFORM_AI_MODEL_DRAFTING": "anthropic/claude-sonnet-5.5",
            "PLATFORM_AI_MODEL_DEEP": "anthropic/claude-sonnet-5.5",
            "PLATFORM_AI_MODEL_NANO": "anthropic/claude-haiku-5.5",
            "PLATFORM_AI_MODEL_TRANSCRIPTION": "google/gemini-3.1-flash-lite",
            "PLATFORM_AI_IMAGE_MODEL": "google/gemini-2.5-flash-image",
            "OPENUI_AUTOFIX_BASE_URL": "https://api.thesys.dev/v1/autofix",
        }
        result = module.update_web_image(self.base, tag, {**base, **ai_secrets, **ai_general})
        envs = {item["key"]: item for item in result["services"][0]["envs"]}
        for key, value in ai_secrets.items():
            self.assertEqual((envs[key]["type"], envs[key]["value"]), ("SECRET", value))
        for key, value in ai_general.items():
            self.assertEqual((envs[key]["type"], envs[key]["value"]), ("GENERAL", value))
        # Idempotent re-run has no duplicate keys.
        again = module.update_web_image(result, tag, {**base, **ai_secrets, **ai_general})
        self.assertEqual(len(again["services"][0]["envs"]), len({item["key"] for item in again["services"][0]["envs"]}))
        # Withdrawing optional AI keys from Infisical removes them cleanly without failing deploy.
        removed = module.update_web_image(result, tag, base)
        remaining_keys = {item["key"] for item in removed["services"][0]["envs"]}
        self.assertFalse(remaining_keys & (set(ai_secrets) | set(ai_general)))
