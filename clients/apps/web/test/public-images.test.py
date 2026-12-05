"""Offline regression checks for public CDN verification."""
import importlib.util
import io
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import urllib.error

spec = importlib.util.spec_from_file_location("public_images", Path(__file__).resolve().parents[1] / "scripts/public-images.py")
publisher = importlib.util.module_from_spec(spec)
spec.loader.exec_module(publisher)


class PublicImagesTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        root = Path(directory.name)
        (root / "public").mkdir()
        (root / "public/image.png").write_bytes(b"image bytes")
        self.root = patch.object(publisher, "ROOT", root)
        self.root.start()
        self.addCleanup(self.root.stop)
        self.item = ("/image.png", "static/hash/image.png")

    def response(self, **headers):
        response = io.BytesIO(b"image bytes")
        response.headers = {
            "Access-Control-Allow-Origin": "*",
            "Cache-Control": publisher.CACHE,
            "Content-Length": "11",
            **headers,
        }
        return response

    def test_verifies_bytes_and_sends_origin_to_cdn(self):
        with patch.object(publisher.urllib.request, "urlopen", return_value=self.response()) as request:
            publisher.verify(self.item)
        self.assertEqual(request.call_args.args[0].get_header("Origin"), "https://shots.oppulence.io")

    def test_rejects_missing_cors_even_when_reusing_an_existing_object(self):
        for operation in [publisher.verify, publisher.upload]:
            with self.subTest(operation=operation.__name__), patch.object(
                publisher.urllib.request, "urlopen", return_value=self.response(**{"Access-Control-Allow-Origin": None})
            ), patch.object(publisher.subprocess, "run") as upload:
                with self.assertRaisesRegex(RuntimeError, "Missing public read CORS"):
                    operation(self.item)
                upload.assert_not_called()

    def test_rejects_bad_cache_policy_or_wrong_bytes(self):
        with patch.object(publisher.urllib.request, "urlopen", return_value=self.response(**{"Cache-Control": "no-cache"})):
            with self.assertRaisesRegex(RuntimeError, "Incorrect cache policy"):
                publisher.verify(self.item)
        (publisher.ROOT / "public/image.png").write_bytes(b"other bytes")
        with patch.object(publisher.urllib.request, "urlopen", return_value=self.response()):
            with self.assertRaisesRegex(RuntimeError, "bytes do not match"):
                publisher.verify(self.item)

    def test_uploads_missing_images_to_remote_r2_and_verifies_delivery(self):
        missing = urllib.error.HTTPError("https://example.test/image.png", 404, "Not found", {}, None)
        self.addCleanup(missing.close)
        with patch.object(publisher.urllib.request, "urlopen", side_effect=[missing, self.response()]), patch.object(
            publisher.subprocess, "run"
        ) as upload:
            upload.return_value.returncode = 0
            publisher.upload(self.item)
        self.assertIn("--remote", upload.call_args.args[0])

    def test_refuses_to_upload_when_cdn_access_is_denied(self):
        denied = urllib.error.HTTPError("https://example.test/image.png", 403, "Forbidden", {}, None)
        self.addCleanup(denied.close)
        with patch.object(publisher.urllib.request, "urlopen", side_effect=denied), patch.object(
            publisher.subprocess, "run"
        ) as upload:
            with self.assertRaises(urllib.error.HTTPError):
                publisher.upload(self.item)
            upload.assert_not_called()


if __name__ == "__main__":
    unittest.main()
